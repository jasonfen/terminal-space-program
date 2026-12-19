// Package sessiondir is the server-side session directory for
// multiplayer (v0.27 S3, ADR 0034): a versioned session.json holding
// the player roster, outstanding invite codes, and the body-catalog
// hash, plus one save envelope per enrolled player (current save.SchemaVersion).
// The local single-player save.json and saves/ directory are never
// touched by anything here.
//
// The Store serialises in-process mutations behind a mutex — every
// ssh session lives in the host's process (the ssh-only MVP has no
// wire), so this is the whole concurrency story. A `serve invite`
// CLI run against a live server is a separate process and races
// last-write-wins; acceptable while sessions are friends-hosted.
package sessiondir

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasonfen/terminal-space-program/internal/atomicfile"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// MetaVersion is the session.json schema version. Bump + migrate on
// shape changes, mirroring the save-envelope discipline.
//
// v1 (v0.27): roster + invites + catalog hash.
// v2 (v0.28 S5): adds Docks — the cross-player-dock cross-ref, so a
// guest riding another player's stack (whose craft therefore isn't in
// its own payload) resumes docked-as-guest on reconnect. A v1
// session.json migrates forward (Docks defaults empty) via
// migrateMetaV1ToV2; live v0.27 sessions never break.
// v3 (ADR 0040, #311/#313): each DockLink gains the in-flight half of
// its record — the parked craft payloads and the request flags. v2
// persisted a dock's identity but not its substance, so a restart under
// a handover destroyed the craft and left the record pointing at
// nothing. A v2 session.json migrates forward via migrateMetaV2ToV3:
// its docks simply carry no payloads, which is exactly what they did.
//
// v4 (schema 15, ADR 0056): the parked payloads are bare save.Craft wire
// structs, not a save envelope, so they never saw the save's v14 -> v15
// port backfill. A v3 session.json migrates forward via migrateMetaV3ToV4,
// which runs that backfill once over every parked payload. It is a version
// step and not a backfill in craft decoding because from v15 a stage with no
// ports has no port, whatever it is called.
//
// v5 (ADR 0040 amendment, 10a): each DockLink gains the per-seat
// acknowledgement state (dirty marks, delivered copies, FromCompositeID,
// Done). A v4 record carries none, and zero means both seats acknowledged,
// which is all v4 could express; migrateMetaV4ToV5 states that explicitly.
//
// v6 (ADR 0066 decision 5): adds Sites, the surface-site ledger (flags and
// wrecks of every player, so they outlive their owner's session and a
// restart). A v5 file has none; migrateMetaV5ToV6 leaves Sites empty.
//
// v7 (ADR 0068 decision 13): each SiteLink gains lz_count and lz_names, the
// base as its owner laid it out. Additive: a v6 record reads one LZ, so there
// is no transform and no migrate function.
//
// v8 (schema 26, ADR 0074 decision 8): the parked craft payloads are bare
// save.Craft structs, and from schema 26 they carry each docked part's mate,
// its flight-dock marks and the t card's port. A v7 record has none and reads
// as the legacy chain, so there is no transform and no migrate function; the
// bump makes a v7 host refuse the file instead of dropping a visitor's port.
// (The ADR planned "MetaVersion 5"; the file was already at 7.)
//
// v9 (schema 27): every SiteLink may be kind 4 (SiteFix, a typed point). No
// transform; the bump makes a v8 host refuse the file instead of reading a
// point as a landing base.
const MetaVersion = 9

// Roster roles. Host is the session's root operator (ADR 0034): the
// player whose machine runs the session, with invite/removal authority
// and the sole power to delegate administration. Admin is a guest the
// host has promoted — it carries the invite/removal capability but not
// delegation (single-rooted escalation, v0.30 S2). Everyone else is a
// guest. The role is a plain persisted string on the roster entry, so
// adding admin is additive: no MetaVersion bump, no migration.
const (
	RoleHost  = "host"
	RoleAdmin = "admin"
	RoleGuest = "guest"
)

// HostFingerprint marks the host's roster entry: the host plays
// in-process over local stdio, so there is no ssh key to print.
const HostFingerprint = "local"

var (
	ErrUnknownInvite = errors.New("sessiondir: unknown or already-used invite code")
	ErrNotEnrolled   = errors.New("sessiondir: fingerprint not in roster")
)

// maxHandleCols bounds a handle by display width, not rune count: 24 CJK
// runes are 48 columns.
const maxHandleCols = 24

// cleanHandle is the one place a handle is normalised on its way into the
// roster: printable runes only, trimmed, at most maxHandleCols columns.
func cleanHandle(h string) string {
	return strings.TrimSpace(ansi.Truncate(strings.TrimSpace(sim.PrintableOnly(h)), maxHandleCols, ""))
}

// cleanStoredHandles applies cleanHandle to a session.json written before
// the filter existed. Fingerprint is the identity, so a seat survives; a
// handle that cleans to nothing becomes "player" and any collision is left
// to repairLegacyHandleCollisions. Reports whether anything changed.
func cleanStoredHandles(m *Meta) bool {
	changed := false
	fix := func(h *string) {
		c := cleanHandle(*h)
		if c == "" && *h != "" {
			c = "player"
		}
		if c != *h {
			*h, changed = c, true
		}
	}
	for i := range m.Roster {
		fix(&m.Roster[i].Handle)
	}
	for i := range m.Invites {
		fix(&m.Invites[i].Handle)
	}
	return changed
}

// foldHandle normalises a handle for case-insensitive comparison
// (#274): "Gern" and "gern" must be treated as the same identity when
// checking uniqueness, even though the stored Handle preserves the
// player's chosen case.
func foldHandle(h string) string { return strings.ToLower(strings.TrimSpace(h)) }

// Player is one roster entry. Fingerprint is the ssh public-key
// SHA256 fingerprint (the stable identity — handles are editable).
type Player struct {
	Fingerprint string    `json:"fingerprint"`
	Handle      string    `json:"handle"`
	Role        string    `json:"role"`
	EnrolledAt  time.Time `json:"enrolled_at"`
	Calibrated  bool      `json:"calibrated"`

	// PendingNote is a durable, deliver-once session note (#274):
	// surfaced to the player as a toast the next time they connect,
	// then cleared via ConsumePendingNote. Additive field — an
	// existing roster row without it deserialises to "", a no-op, so
	// no MetaVersion bump is needed (same additive precedent as Role
	// gaining RoleAdmin). Used today for the legacy handle-collision
	// auto-rename: both the renamed player and the collision
	// counterpart who kept their name get one, so both learn a
	// previously-ambiguous pair is now distinct.
	PendingNote string `json:"pending_note,omitempty"`

	// Look is this player's F8 look (ADR 0072 decision 6): "dots",
	// "solid-coarse" or "solid-fine". Additive like PendingNote: a row
	// without it reads as "" (dots), and an older build's json.Unmarshal
	// ignores the unknown key, so no MetaVersion bump.
	Look string `json:"look,omitempty"`

	// Ground is this player's F6 ground pictures (ADR 0080 decision 9):
	// "clouds-relief", "relief", "clouds" or "none". Additive like Look: a
	// row without it reads as "" (both), so no MetaVersion bump.
	Ground string `json:"ground,omitempty"`
}

// Invite is one outstanding (unredeemed) invite code. The handle is
// pre-bound at mint and editable at enroll (ADR 0034 addendum).
type Invite struct {
	Code      string    `json:"code"`
	Handle    string    `json:"handle"`
	CreatedAt time.Time `json:"created_at"`
}

// DockLink is one cross-player dock's durable cross-ref (v0.28 S5, ADR
// 0034 §6). It is the persisted, serialisable subset of the live
// relay.DockRecord — enough for a reconnecting session to resume: the
// stack owner + composite, and the guest player + their craft riding in
// it. The transient in-flight payloads (the craft handoffs) are NOT
// persisted; a dock that was mid-handshake at shutdown resolves fresh.
// Phase is the relay.DockPhase int (0 pending / 1 active); sessiondir
// stays below relay so it carries the raw int rather than importing it.
//
// v3 (ADR 0040) adds the in-flight half. A craft parked on a dock record
// — a migrating stack mid-[J], a Parcel awaiting an absent guest — exists
// NOWHERE else, so it is persisted here as the save package's per-craft
// wire form (the same shape a save carries). The request flags ride along
// for the same reason: a keypress in flight at shutdown must still be
// waiting when the recipient comes back.
type DockLink struct {
	ID            uint64 `json:"id"`
	Owner         string `json:"owner"`
	OwnerHandle   string `json:"owner_handle,omitempty"`
	DockerCraftID uint64 `json:"docker_craft_id"`
	CompositeID   uint64 `json:"composite_id,omitempty"`
	GuestOwner    string `json:"guest_owner"`
	GuestHandle   string `json:"guest_handle,omitempty"`
	GuestCraftID  uint64 `json:"guest_craft_id"`
	Phase         int    `json:"phase"`

	// In-flight handoffs (v3+). Omitted entirely for a settled dock, so a
	// session.json for a session that never parks a payload looks exactly
	// like its v2 self.
	GuestPayload    *save.Craft `json:"guest_payload,omitempty"`
	ReturnPayload   *save.Craft `json:"return_payload,omitempty"`
	TransferPayload *save.Craft `json:"transfer_payload,omitempty"`
	UndockAsk       bool        `json:"undock_ask,omitempty"`
	UndockRefused   bool        `json:"undock_refused,omitempty"`
	TransferTo      string      `json:"transfer_to,omitempty"`
	Aborted         bool        `json:"aborted,omitempty"`
	ReleaseAsk      bool        `json:"release_ask,omitempty"`
	ReleaseAsParcel bool        `json:"release_as_parcel,omitempty"`
	Parcel          bool        `json:"parcel,omitempty"`
	ParcelAtNano    int64       `json:"parcel_at_unix_nano,omitempty"`
	ReclaimNotice   bool        `json:"reclaim_notice,omitempty"`
	// ReclaimAtNano is the absent owner's sim-time when an empty-seat
	// reclaim's stack was lifted out of their persisted program (review
	// finding on ADR 0040 §4) — carried so a restart between the reclaim
	// and its delivery doesn't lose the stamp the Kepler-advance at
	// delivery needs.
	ReclaimAtNano int64 `json:"reclaim_at_unix_nano,omitempty"`
	// DockNotice (ADR 0038 S1) is the absorbed guest's pending "you just got
	// docked" chip, owed at fuse — round-tripped so a restart between the
	// fuse and the guest's next tick doesn't drop it.
	DockNotice bool `json:"dock_notice,omitempty"`
	// ReturnAtNano (ADR 0038 S2) is the release-time stamp a live undock's
	// subspace-gap placement reads at delivery, generalising ParcelAtNano to
	// every return, not just Parcels.
	ReturnAtNano int64 `json:"return_at_unix_nano,omitempty"`
	// End / EndHandle (ADR 0054 slice E) mark a record the purge of its other
	// party is ending ("transfer" or "handback") and carry the purged
	// player's display handle for the survivor's chip. Additive: absent on
	// every ordinary record, ignored by a build that predates them.
	End       string `json:"end,omitempty"`
	EndHandle string `json:"end_handle,omitempty"`
	// HandOverAsk (ADR 0057 conflict 2a) is the rider's pending cargo
	// hand-over, durable like every other ledger ask so a restart between the
	// press and the stack owner's tick cannot eat it. Additive: absent on every
	// ordinary record, ignored by a build that predates it.
	HandOverAsk bool `json:"hand_over_ask,omitempty"`

	// v5 (ADR 0040 amendment, 10a): the per-seat acknowledgement state. A
	// zero value on every field means "both seats acknowledged", which is all
	// a v4 file could express. OwnerCopy / GuestCopy are the Vessel last
	// delivered into that seat's World, kept until the seat saves.
	OwnerDirty      bool        `json:"owner_dirty,omitempty"`
	GuestDirty      bool        `json:"guest_dirty,omitempty"`
	OwnerCopy       *save.Craft `json:"owner_copy,omitempty"`
	GuestCopy       *save.Craft `json:"guest_copy,omitempty"`
	FromCompositeID uint64      `json:"from_composite_id,omitempty"`
	// Done marks a settled record: the dock's work is finished and it lingers
	// only until both seats have acknowledged.
	Done bool `json:"done,omitempty"`
}

// Meta is the session.json shape.
type Meta struct {
	Version         int      `json:"version"`
	BodyCatalogHash string   `json:"body_catalog_hash"`
	Roster          []Player `json:"roster"`
	Invites         []Invite `json:"invites"`
	// Docks is the cross-player-dock cross-ref (v2+, v0.28 S5). Empty
	// in a fresh or non-docking session; the serve layer syncs it from
	// the live relay ledger on change.
	Docks []DockLink `json:"docks,omitempty"`
	// Sites is the surface-site ledger (v6+, ADR 0066 decision 5).
	Sites []SiteLink `json:"sites,omitempty"`
}

// SiteLink is one planted site in the ledger: owner fingerprint + the
// owner's own site id are the identity. BodyID is the catalog body ID (the
// cross-player identity, the wire's and the ghosts'), not the English name a
// World stores. Kind is sim.SiteKind.
type SiteLink struct {
	Owner         string   `json:"owner"`
	OwnerHandle   string   `json:"owner_handle,omitempty"`
	ID            uint64   `json:"id"`
	BodyID        string   `json:"body_id"`
	System        string   `json:"system"`
	LatDeg        float64  `json:"lat_deg"`
	LonDeg        float64  `json:"lon_deg"`
	Kind          int      `json:"kind,omitempty"`
	Name          string   `json:"name"`
	CraftID       uint64   `json:"craft_id,omitempty"`
	PlantedAtNano int64    `json:"planted_at_nano"`
	UpdatedAtNano int64    `json:"updated_at_nano"`
	LZCount       int      `json:"lz_count,omitempty"` // v7 (ADR 0068): 0 = one LZ
	LZNames       []string `json:"lz_names,omitempty"`
	SaveID        string   `json:"save_id,omitempty"` // #891: the owner's save this site came from; empty = pre-#891
}

// Store owns one session directory. All mutations re-read
// session.json under the lock, so a CLI mint between server reads is
// picked up on the next connect.
type Store struct {
	dir string
	mu  sync.Mutex
	// readOnly stores never create the dir, the lock file, or rewrite
	// session.json; built by OpenReadOnly for inspection commands.
	readOnly bool
}

// OpenReadOnly opens an existing session dir for reading only: it does
// not create the directory, does not initialise session.json, and does
// not run the legacy handle-collision repair. A missing session is an
// error naming the path. Use Meta on the result; mutators are not safe
// on a read-only store.
func OpenReadOnly(dir string) (*Store, error) {
	if _, err := os.Stat(filepath.Join(dir, "session.json")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("sessiondir: no session at %s (nothing has been served or invited yet)", dir)
		}
		return nil, fmt.Errorf("sessiondir: %w", err)
	}
	return &Store{dir: dir, readOnly: true}, nil
}

// DefaultDir is $XDG_STATE_HOME/terminal-space-program/session
// (falling back to ~/.local/state), sibling of save.json and saves/.
func DefaultDir() (string, error) {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "terminal-space-program", "session"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".local", "state", "terminal-space-program", "session"), nil
}

// Open creates the directory if needed and initialises session.json
// on first use, stamping the current body-catalog hash. Opening an
// EXISTING session also repairs any legacy roster handle collision
// (#274, see dedupeRosterHandles) — a one-shot fix-up run at load,
// mirroring the versioned migration ladder but keyed on content
// rather than a version number, since case-insensitive uniqueness
// wasn't the persisted shape changing, just a rule that used to be
// unenforced.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "players"), 0o755); err != nil {
		return nil, fmt.Errorf("sessiondir: %w", err)
	}
	s := &Store{dir: dir}
	defer s.lock()()
	if _, err := os.Stat(s.metaPath()); errors.Is(err, os.ErrNotExist) {
		hash, err := bodies.CatalogHash()
		if err != nil {
			return nil, fmt.Errorf("sessiondir: catalog hash: %w", err)
		}
		if err := s.writeMeta(Meta{Version: MetaVersion, BodyCatalogHash: hash}); err != nil {
			return nil, err
		}
		return s, nil
	}
	m, err := s.readMeta()
	if err != nil {
		return nil, err
	}
	cleaned := cleanStoredHandles(&m)
	if repairLegacyHandleCollisions(&m) || cleaned {
		if err := s.writeMeta(m); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// repairLegacyHandleCollisions runs dedupeRosterHandles over m.Roster
// (seeded against m.Invites too, #329) and, for each rename it makes,
// logs a server-log line and stamps a PendingNote on both the renamed
// player and the collision counterpart who kept their name (#274).
// Reports whether it changed anything, so the caller only persists
// when there was something to persist.
func repairLegacyHandleCollisions(m *Meta) bool {
	renames := dedupeRosterHandles(m.Roster, m.Invites)
	for _, r := range renames {
		log.Printf("sessiondir: legacy roster handle collision at load — renamed %q to %q (fingerprint %s) to keep handles case-insensitively unique (#274)", r.From, r.To, r.Fingerprint)
		for i := range m.Roster {
			switch {
			case m.Roster[i].Fingerprint == r.Fingerprint:
				m.Roster[i].PendingNote = appendPendingNote(m.Roster[i].PendingNote, fmt.Sprintf(
					"your handle collided with another player's (case-insensitively) — you've been renamed to %q so you can both be DMed unambiguously", r.To))
			case foldHandle(m.Roster[i].Handle) == foldHandle(r.From) && m.Roster[i].Fingerprint != r.Fingerprint:
				m.Roster[i].PendingNote = appendPendingNote(m.Roster[i].PendingNote, fmt.Sprintf(
					"a roster handle collision with your name was resolved — the other player is now %q", r.To))
			}
		}
	}
	return len(renames) > 0
}

// appendPendingNote adds a newly-learned fact to a player's pending
// session note (#329) instead of overwriting it. A player can
// accumulate more than one unconsumed fact across separate repair
// passes (renamed in one pass, then a collision counterpart in a
// later one, or vice versa) — ConsumePendingNote still delivers and
// clears the combined string exactly once, so nothing here changes
// the deliver-once contract, it just means the single delivery can
// carry more than one sentence. toast display is one line (App.Toast
// / a.toast — see tui/app.go), so facts are joined with "; " rather
// than a newline.
func appendPendingNote(existing, add string) string {
	if existing == "" {
		return add
	}
	return existing + "; " + add
}

// handleRename is one deterministic legacy-collision fix dedupeRosterHandles made.
type handleRename struct {
	Fingerprint string
	From        string
	To          string
}

// dedupeRosterHandles walks roster in enrollment order (its natural
// append order — the host first, guests in the order they enrolled)
// and renames any entry whose handle case-insensitively collides with
// an EARLIER entry: the Nth colliding handle becomes "<handle>2",
// "<handle>3", ... skipping any candidate suffix that is already
// TAKEN — by any roster handle, any outstanding invite's pre-bound
// handle, or a rename target already chosen earlier in this same
// pass. It mutates roster in place and returns the renames made.
//
// `reserved` is seeded from EVERY roster handle and EVERY invite
// handle up front, before any renaming happens (#329) — not built up
// incrementally as the loop goes. The earlier incremental version let
// a rename target land on a handle belonging to an entry not yet
// visited (e.g. roster [gern(A), gern(B), gern2(C)]: B's first free
// candidate "gern2" wasn't "seen" yet at B's turn, so B took C's own
// handle, and C — who never collided with anyone — got displaced by
// C's own turn exposing the manufactured collision). Seeding
// up front closes that: a candidate can never take a handle that
// exists ANYWHERE, roster or invite, at the time the repair runs.
//
// `firstSeen` is the separate, still-incremental set that decides
// whether THIS entry is itself a duplicate needing a rename — the
// canonical (first-seen) holder of a handle is never renamed.
//
// This is a pure function of roster order, handles, and invites, so
// calling it again on an already-fixed roster (or, if the caller
// never persists, on the same still-colliding input) always
// reproduces the same result — "gern2", never "gern22" — which is
// what makes the legacy fix at Open safe to run on every load rather
// than exactly once (#274).
func dedupeRosterHandles(roster []Player, invites []Invite) []handleRename {
	reserved := make(map[string]bool, len(roster)+len(invites))
	for i := range roster {
		reserved[foldHandle(roster[i].Handle)] = true
	}
	for _, inv := range invites {
		reserved[foldHandle(inv.Handle)] = true
	}
	firstSeen := make(map[string]bool, len(roster))
	var renames []handleRename
	for i := range roster {
		folded := foldHandle(roster[i].Handle)
		if !firstSeen[folded] {
			firstSeen[folded] = true
			continue
		}
		orig := roster[i].Handle
		suffix := 2
		var next, foldedNext string
		for {
			next = fmt.Sprintf("%s%d", orig, suffix)
			foldedNext = foldHandle(next)
			if !reserved[foldedNext] {
				break
			}
			suffix++
		}
		reserved[foldedNext] = true
		firstSeen[foldedNext] = true
		roster[i].Handle = next
		renames = append(renames, handleRename{
			Fingerprint: roster[i].Fingerprint,
			From:        orig,
			To:          next,
		})
	}
	return renames
}

// ConsumePendingNote returns and clears fingerprint's pending session
// note (#274), if any — empty string and no error when there is none.
// Clearing is persisted immediately so the note is delivered exactly
// once, even if the process restarts between the read and the next
// mutation.
func (s *Store) ConsumePendingNote(fingerprint string) (string, error) {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return "", err
	}
	for i := range m.Roster {
		if m.Roster[i].Fingerprint == fingerprint && m.Roster[i].PendingNote != "" {
			note := m.Roster[i].PendingNote
			m.Roster[i].PendingNote = ""
			return note, s.writeMeta(m)
		}
	}
	return "", nil
}

// SetLook records fingerprint's F8 look on their roster row (ADR 0072),
// persisted immediately so it survives a reconnect and a host restart.
func (s *Store) SetLook(fingerprint, look string) error {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return err
	}
	for i := range m.Roster {
		if m.Roster[i].Fingerprint == fingerprint {
			m.Roster[i].Look = look
			return s.writeMeta(m)
		}
	}
	return ErrNotEnrolled
}

// SetGround records fingerprint's F6 ground choice on their roster row (ADR
// 0080 decision 9), persisted immediately like SetLook.
func (s *Store) SetGround(fingerprint, ground string) error {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return err
	}
	for i := range m.Roster {
		if m.Roster[i].Fingerprint == fingerprint {
			m.Roster[i].Ground = ground
			return s.writeMeta(m)
		}
	}
	return ErrNotEnrolled
}

func (s *Store) metaPath() string { return filepath.Join(s.dir, "session.json") }

// Meta returns a fresh read of session.json.
func (s *Store) Meta() (Meta, error) {
	defer s.lock()()
	return s.readMeta()
}

func (s *Store) readMeta() (Meta, error) {
	data, err := os.ReadFile(s.metaPath())
	if err != nil {
		return Meta{}, fmt.Errorf("sessiondir: %w", err)
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return Meta{}, fmt.Errorf("sessiondir: parse session.json: %w", err)
	}
	if m.Version > MetaVersion {
		return Meta{}, fmt.Errorf("sessiondir: session.json version %d is newer than this build (%d)", m.Version, MetaVersion)
	}
	migrateMeta(&m)
	return m, nil
}

// migrateMeta walks a just-read Meta forward through the typed migration
// ladder to the current MetaVersion, mirroring save.Load's per-step
// migrateV{N}toV{N+1} discipline. Each step is a pure shape fix; the last
// stamps Version = MetaVersion so a re-write persists at the current schema.
func migrateMeta(m *Meta) {
	if m.Version < 2 {
		migrateMetaV1ToV2(m)
	}
	if m.Version < 3 {
		migrateMetaV2ToV3(m)
	}
	if m.Version < 4 {
		migrateMetaV3ToV4(m)
	}
	if m.Version < 5 {
		migrateMetaV4ToV5(m)
	}
	if m.Version < 6 {
		migrateMetaV5ToV6(m)
	}
	m.Version = MetaVersion
}

// migrateMetaV5ToV6: a v5 session has no site ledger, so Sites is empty (the
// players' flags come back from their own saves on connect, decision 5).
func migrateMetaV5ToV6(m *Meta) { m.Sites = nil }

// migrateMetaV4ToV5 reads every v4 dock as fully acknowledged: no seat dirty,
// no copy held, not settled. A v4 file cannot carry those fields, so this only
// fixes the meaning of the zero value.
func migrateMetaV4ToV5(m *Meta) {
	for i := range m.Docks {
		d := &m.Docks[i]
		d.OwnerDirty, d.GuestDirty, d.Done = false, false, false
		d.OwnerCopy, d.GuestCopy, d.FromCompositeID = nil, nil, 0
	}
}

// migrateMetaV3ToV4 backfills the v15 per-stage ports and the HasLaunchSite
// flag on every parked dock payload, by the same rule as the save envelope's
// v14 -> v15 step (save.MigrateWireCraftV14ToV15). It runs only on a file
// still at v3, so a v4 file's port-less stages are never given ports by name.
func migrateMetaV3ToV4(m *Meta) {
	for i := range m.Docks {
		save.MigrateWireCraftV14ToV15(m.Docks[i].GuestPayload)
		save.MigrateWireCraftV14ToV15(m.Docks[i].ReturnPayload)
		save.MigrateWireCraftV14ToV15(m.Docks[i].TransferPayload)
	}
}

// migrateMetaV1ToV2 carries a v0.27 session (roster/invites, no docks)
// forward: v1 had no cross-player docking, so Docks is simply absent. The
// nil default is already correct — the function exists to keep the ladder
// explicit and to give the next shape change a home. v0.28 S5.
func migrateMetaV1ToV2(m *Meta) {
	if m.Docks == nil {
		m.Docks = nil // explicit: a v1 session never had docks
	}
}

// migrateMetaV2ToV3 carries a v0.28-era session forward (ADR 0040): v2
// persisted a dock's identity but not its substance, so every restored
// link arrives with no parked payload and no pending request flag —
// which is precisely the state it was in. The zero values are already
// correct; clearing them explicitly keeps the ladder honest and makes
// the one thing v2 could NOT express visible at the seam. A v2 record
// whose composite resolves in nobody's World is still reaped by the
// #309 path on the owner's first reconcile.
func migrateMetaV2ToV3(m *Meta) {
	for i := range m.Docks {
		m.Docks[i].GuestPayload = nil
		m.Docks[i].ReturnPayload = nil
		m.Docks[i].TransferPayload = nil
		m.Docks[i].UndockAsk = false
		m.Docks[i].UndockRefused = false
		m.Docks[i].TransferTo = ""
		m.Docks[i].Aborted = false
		m.Docks[i].ReleaseAsk = false
		m.Docks[i].ReleaseAsParcel = false
		m.Docks[i].Parcel = false
		m.Docks[i].ParcelAtNano = 0
		m.Docks[i].ReclaimNotice = false
		m.Docks[i].ReclaimAtNano = 0
	}
}

// SetDocks persists the cross-player-dock cross-ref (v0.28 S5). The serve
// layer calls it when the live relay ledger changes, so a reconnecting
// guest resumes docked-as-guest. Re-reads under the lock so a concurrent
// roster edit isn't clobbered.
func (s *Store) SetDocks(docks []DockLink) error {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return err
	}
	m.Docks = docks
	return s.writeMeta(m)
}

// SetSites persists the surface-site ledger (v6). Re-reads under the lock so
// a concurrent roster or dock write is not clobbered.
func (s *Store) SetSites(sites []SiteLink) error {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return err
	}
	m.Sites = sites
	return s.writeMeta(m)
}

// writeMeta persists atomically (tmpfile + rename), matching the save
// package's crash discipline.
func (s *Store) writeMeta(m Meta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("sessiondir: %w", err)
	}
	// shortcut: no directory fsync after the rename (guards losing the rename, not truncation); add if a lost write bites.
	if err := atomicfile.Write(s.metaPath(), data, 0o644); err != nil {
		return fmt.Errorf("sessiondir: %w", err)
	}
	return nil
}

// EnsureHost auto-enrolls the serving player as roster entry #1 with
// the Host role on first --serve (idempotent — an existing host entry
// is returned untouched, so a renamed handle survives restarts).
func (s *Store) EnsureHost(handle string) (Player, error) {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return Player{}, err
	}
	for _, p := range m.Roster {
		if p.Role == RoleHost {
			return p, nil
		}
	}
	host := Player{
		Fingerprint: HostFingerprint,
		Handle:      handle,
		Role:        RoleHost,
		EnrolledAt:  time.Now().UTC(),
		Calibrated:  true, // the host's own terminal is theirs to judge
	}
	m.Roster = append([]Player{host}, m.Roster...)
	return host, s.writeMeta(m)
}

// MintInvite creates a one-time code pre-bound to handle. The handle
// must be case-insensitively unique against both the roster and any
// other outstanding invite (#274) — refused here rather than left to
// surface only once the guest tries to enroll, so the host learns
// about a collision before ever handing out a code that can't land.
func (s *Store) MintInvite(handle string) (Invite, error) {
	handle = cleanHandle(handle)
	if handle == "" {
		return Invite{}, errors.New("sessiondir: invite needs a handle")
	}
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return Invite{}, err
	}
	if p, ok := findHandleCollision(handle, m.Roster, m.Invites); ok {
		return Invite{}, fmt.Errorf("sessiondir: handle %q collides with %q (case-insensitive) — pick a different handle", handle, p)
	}
	code, err := mintCode()
	if err != nil {
		return Invite{}, err
	}
	inv := Invite{Code: code, Handle: handle, CreatedAt: time.Now().UTC()}
	m.Invites = append(m.Invites, inv)
	return inv, s.writeMeta(m)
}

// findHandleCollision reports the first existing roster handle or
// outstanding invite handle that case-insensitively matches handle,
// if any.
func findHandleCollision(handle string, roster []Player, invites []Invite) (string, bool) {
	folded := foldHandle(handle)
	for _, p := range roster {
		if foldHandle(p.Handle) == folded {
			return p.Handle, true
		}
	}
	for _, inv := range invites {
		if foldHandle(inv.Handle) == folded {
			return inv.Handle, true
		}
	}
	return "", false
}

// mintCode returns a short read-out-loud code ("AB2C-DE3F"): 40 bits
// from crypto/rand in base32 (A–Z, 2–7 — no 0/O or 1/I confusion).
func mintCode() (string, error) {
	raw := make([]byte, 5)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sessiondir: %w", err)
	}
	c := base32.StdEncoding.EncodeToString(raw) // 8 chars, no padding at 5 bytes
	return c[:4] + "-" + c[4:], nil
}

// Peek validates an invite code without consuming it — the enroll
// flow shows the pre-bound handle for editing before committing.
func (s *Store) Peek(code string) (Invite, error) {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return Invite{}, err
	}
	for _, inv := range m.Invites {
		if normalizeCode(inv.Code) == normalizeCode(code) {
			return inv, nil
		}
	}
	return Invite{}, ErrUnknownInvite
}

// Enroll redeems the code (one-time) and adds the player to the
// roster in a single locked step. The code is re-validated here, so a
// Peek that raced another enrollment fails cleanly instead of
// double-spending. Calibrated is stamped true — the enroll flow runs
// behind the calibration card.
func (s *Store) Enroll(code, fingerprint, handle string) (Player, error) {
	handle = cleanHandle(handle)
	if handle == "" {
		return Player{}, errors.New("sessiondir: handle can't be empty")
	}
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return Player{}, err
	}
	// One roster entry per key (review follow-up): a fingerprint that
	// is already enrolled — a second concurrent session redeeming a
	// second code — gets its existing identity back and the code is
	// NOT spent. RemovePlayer's single-match delete stays sound.
	for _, p := range m.Roster {
		if p.Fingerprint == fingerprint {
			return p, nil
		}
	}
	idx := -1
	for i, inv := range m.Invites {
		if normalizeCode(inv.Code) == normalizeCode(code) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Player{}, ErrUnknownInvite
	}
	// Case-insensitive uniqueness against the roster AND any OTHER
	// outstanding invite (#274, #332) — checked here, not just at
	// mint, because the handle is editable at this step (ADR 0034
	// addendum) and could be hand-edited into a collision even when
	// the pre-bound handle was clean. Matches MintInvite's own
	// comparison set: without the invite check, a handle minted for
	// one player but not yet redeemed could be claimed by a second
	// player enrolling first, permanently orphaning the first player's
	// code. otherInvites excludes the invite being redeemed itself —
	// the overwhelmingly common path is accepting the pre-bound
	// handle unedited, which must not "collide" with its own
	// still-outstanding invite. Checked BEFORE consuming the invite,
	// so a refusal leaves the code intact for a retry with a
	// different handle.
	otherInvites := make([]Invite, 0, len(m.Invites))
	for i, inv := range m.Invites {
		if i != idx {
			otherInvites = append(otherInvites, inv)
		}
	}
	if collidesWith, ok := findHandleCollision(handle, m.Roster, otherInvites); ok {
		return Player{}, fmt.Errorf("sessiondir: handle %q collides with %q (case-insensitive) — pick a different handle", handle, collidesWith)
	}
	m.Invites = append(m.Invites[:idx], m.Invites[idx+1:]...)
	p := Player{
		Fingerprint: fingerprint,
		Handle:      handle,
		Role:        RoleGuest,
		EnrolledAt:  time.Now().UTC(),
		Calibrated:  true,
	}
	m.Roster = append(m.Roster, p)
	return p, s.writeMeta(m)
}

func normalizeCode(c string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(c), "-", ""))
}

// RevokeInvite deletes an unredeemed code. ErrUnknownInvite when the
// code doesn't exist (already redeemed, already revoked, or a typo).
func (s *Store) RevokeInvite(code string) error {
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return err
	}
	for i, inv := range m.Invites {
		if normalizeCode(inv.Code) == normalizeCode(code) {
			m.Invites = append(m.Invites[:i], m.Invites[i+1:]...)
			return s.writeMeta(m)
		}
	}
	return ErrUnknownInvite
}

// RemovePlayer drops a guest from the roster: their key no longer
// resumes and they'd need a fresh invite. The persisted payload stays
// on disk — a re-invited player finds their program intact. The host
// entry can't be removed. A live session isn't kicked (MVP): removal
// gates the NEXT connect.
func (s *Store) RemovePlayer(fingerprint string) error {
	if fingerprint == HostFingerprint {
		return errors.New("sessiondir: can't remove the host")
	}
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return err
	}
	for i, p := range m.Roster {
		if p.Fingerprint == fingerprint {
			m.Roster = append(m.Roster[:i], m.Roster[i+1:]...)
			return s.writeMeta(m)
		}
	}
	return ErrNotEnrolled
}

// MayAdminister reports whether the given fingerprint may perform
// session-admin actions — minting/revoking invites and removing
// players. It is the single authorization predicate the serve-layer
// handler consults before acting (v0.30 S1, #222): authorization is a
// capability decided here, in the store, not a UI-presentation detail.
// Today only the host qualifies; the admin role (v0.30 S2) extends
// RoleMayAdminister without touching any caller. An unknown or
// unenrolled fingerprint may not administer.
func (s *Store) MayAdminister(fingerprint string) bool {
	p, err := s.FindPlayer(fingerprint)
	if err != nil {
		return false
	}
	return RoleMayAdminister(p.Role)
}

// RoleMayAdminister centralises which roster roles carry the admin
// capability (mint/revoke invites, remove guests). The host and any
// promoted admin qualify; a plain guest does not.
func RoleMayAdminister(role string) bool {
	return role == RoleHost || role == RoleAdmin
}

// MayDelegate reports whether the fingerprint may promote a guest to
// admin or demote an admin back to guest. Single-rooted escalation
// (v0.30 S2): only the host delegates administration — an admin can
// neither create nor remove another admin. Kept distinct from
// MayAdminister so the escalation tree stays single-rooted.
func (s *Store) MayDelegate(fingerprint string) bool {
	p, err := s.FindPlayer(fingerprint)
	if err != nil {
		return false
	}
	return p.Role == RoleHost
}

// MayRemove reports whether actor may remove target from the roster
// (v0.30 S3, #224) — the guardrail matrix for the first admin power that
// can lock someone out. The rules keep escalation single-rooted:
//
//   - the actor must carry the admin capability (host or admin);
//   - nobody removes themselves (avoids a self-inflicted lockout);
//   - nobody removes the host (the session's root);
//   - an admin may not remove another admin — only the host may
//     (mirrors promotion being host-only).
//
// Both fingerprints must be enrolled. The store's RemovePlayer still
// guards the host independently; this predicate is the actor-aware gate
// the serve handler consults before calling it.
func (s *Store) MayRemove(actor, target string) bool {
	if actor == target {
		return false
	}
	m, err := s.Meta()
	if err != nil {
		return false
	}
	var actorRole, targetRole string
	var haveActor, haveTarget bool
	for _, p := range m.Roster {
		switch p.Fingerprint {
		case actor:
			actorRole, haveActor = p.Role, true
		case target:
			targetRole, haveTarget = p.Role, true
		}
	}
	if !haveActor || !haveTarget {
		return false
	}
	if !RoleMayAdminister(actorRole) {
		return false
	}
	if targetRole == RoleHost {
		return false
	}
	if actorRole == RoleAdmin && targetRole == RoleAdmin {
		return false
	}
	return true
}

// PromoteAdmin grants the admin role to an enrolled guest by
// fingerprint. Idempotent — re-promoting an admin is a no-op. The host
// is rejected (already root) and an unknown fingerprint returns
// ErrNotEnrolled. Only the host should call this (enforced at the
// handler via MayDelegate); the store guards the host-role invariant.
func (s *Store) PromoteAdmin(fingerprint string) error {
	return s.setRole(fingerprint, RoleAdmin)
}

// DemoteAdmin returns an admin to guest by fingerprint. Idempotent for
// a player already a guest; rejects the host and unknown fingerprints.
func (s *Store) DemoteAdmin(fingerprint string) error {
	return s.setRole(fingerprint, RoleGuest)
}

// setRole is the shared guest↔admin role mutation. The host's role is
// immutable (it is the single root); an unknown fingerprint is
// ErrNotEnrolled.
func (s *Store) setRole(fingerprint, role string) error {
	if fingerprint == HostFingerprint {
		return errors.New("sessiondir: can't change the host's role")
	}
	defer s.lock()()
	m, err := s.readMeta()
	if err != nil {
		return err
	}
	for i := range m.Roster {
		if m.Roster[i].Fingerprint == fingerprint {
			if m.Roster[i].Role == RoleHost {
				return errors.New("sessiondir: can't change the host's role")
			}
			m.Roster[i].Role = role
			return s.writeMeta(m)
		}
	}
	return ErrNotEnrolled
}

// FindPlayer looks a fingerprint up in the roster.
func (s *Store) FindPlayer(fingerprint string) (Player, error) {
	m, err := s.Meta()
	if err != nil {
		return Player{}, err
	}
	for _, p := range m.Roster {
		if p.Fingerprint == fingerprint {
			return p, nil
		}
	}
	return Player{}, ErrNotEnrolled
}

// payloadPath maps a fingerprint to its envelope file. Fingerprints
// contain '/' (base64), so the filename is a sha256 hex of it.
func (s *Store) payloadPath(fingerprint string) string {
	sum := sha256.Sum256([]byte(fingerprint))
	return filepath.Join(s.dir, "players", hex.EncodeToString(sum[:])+".json")
}

// reportPath maps a fingerprint to its persisted craft report (ADR 0066
// decision 14): <dir>/reports/<sha256(fp)>.json.
func (s *Store) reportPath(fingerprint string) string {
	sum := sha256.Sum256([]byte(fingerprint))
	return filepath.Join(s.dir, "reports", hex.EncodeToString(sum[:])+".json")
}

// WriteReport stores one owner's last report atomically, last writer wins,
// and skips the write when the file already holds exactly these bytes. It
// takes no session lock: reports/ is its own directory and each owner has
// one file. Reports whether it wrote.
func (s *Store) WriteReport(fingerprint string, data []byte) (bool, error) {
	path := s.reportPath(fingerprint)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, atomicfile.Write(path, data, 0o644)
}

// ReadReports returns every persisted report's bytes (unreadable files are
// skipped; the next report rewrites them).
func (s *Store) ReadReports() [][]byte {
	files, _ := filepath.Glob(filepath.Join(s.dir, "reports", "*.json"))
	var out [][]byte
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			out = append(out, b)
		}
	}
	return out
}

// RemoveReport deletes one owner's persisted report (kick and delete
// vessels).
func (s *Store) RemoveReport(fingerprint string) {
	_ = os.Remove(s.reportPath(fingerprint))
}

// RemoveAllReports deletes every persisted report (--reset-fleet).
func (s *Store) RemoveAllReports() {
	_ = os.RemoveAll(filepath.Join(s.dir, "reports"))
}

// RecordingsDir is where one player's Flight Recordings live (ADR 0062):
// <dir>/recordings/<handle>. The handle may be a raw fingerprint (a kicked
// player's row is gone), which holds '/', so anything outside [A-Za-z0-9._-]
// becomes '_' and the result is always one path component.
func (s *Store) RecordingsDir(handle string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			return r
		}
		return '_'
	}, handle)
	if name == "" || name == "." || name == ".." {
		name = "_" + name
	}
	return filepath.Join(s.dir, "recordings", name)
}

// SavePlayer persists the player's world as a save envelope at the
// package's current SchemaVersion (the existing save machinery,
// arbitrary path).
func (s *Store) SavePlayer(fingerprint string, w *sim.World) error {
	return save.Save(w, s.payloadPath(fingerprint))
}

// LoadPlayer restores the player's world. fs.ErrNotExist means no
// payload yet (first session); save.ErrCatalogMismatch propagates so
// the connect path can reject rather than corrupt (ADR 0034 — reuses
// the existing save mechanism).
func (s *Store) LoadPlayer(fingerprint string) (*sim.World, error) {
	return save.Load(s.payloadPath(fingerprint))
}

// HasPayload reports whether the player has a persisted world.
func (s *Store) HasPayload(fingerprint string) bool {
	_, err := os.Stat(s.payloadPath(fingerprint))
	return err == nil
}

// LatestSimTime scans every persisted player payload for the maximum
// stored subspace time. It backs --reset-fleet's epoch
// (internal/serve/resetfleet.go), which wants every clock aligned
// forward to the furthest-advanced payload. It is NOT where a new
// player joins — see EarliestSimTime for that (ADR 0034 §7 amendment
// / ADR 0045 S3). ok is false when no payload parses. Unreadable
// files are skipped: this scan is a floor, not an integrity check.
func (s *Store) LatestSimTime() (time.Time, bool) {
	return s.scanSimTime(func(t, best time.Time) bool { return t.After(best) })
}

// EarliestSimTime scans every persisted player payload for the
// minimum stored subspace time — the furthest-behind stored payload,
// which is where a new player joins when nobody is live (ADR 0034 §7
// amendment / ADR 0045 S3, closing #247/#396). A lid-open session
// that ran unattended and persisted a payload days ahead must not be
// able to keep pulling new joiners forward after its owner
// disconnects; the furthest-behind payload is the safe (recoverable
// via forward-only Sync) choice instead. ok is false when no payload
// parses.
func (s *Store) EarliestSimTime() (time.Time, bool) {
	return s.scanSimTime(func(t, best time.Time) bool { return t.Before(best) })
}

// scanSimTime walks every persisted player payload and folds their
// stored subspace times with better, which reports whether candidate
// t improves on the running best. Unreadable or unparsable files are
// skipped.
func (s *Store) scanSimTime(better func(t, best time.Time) bool) (time.Time, bool) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "players"))
	if err != nil {
		return time.Time{}, false
	}
	var best time.Time
	found := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, "players", e.Name()))
		if err != nil {
			continue
		}
		var probe struct {
			Payload struct {
				SimTimeNano int64 `json:"sim_time_unix_nano"`
			} `json:"payload"`
		}
		if json.Unmarshal(data, &probe) != nil || probe.Payload.SimTimeNano == 0 {
			continue
		}
		t := time.Unix(0, probe.Payload.SimTimeNano).UTC()
		if !found || better(t, best) {
			best = t
			found = true
		}
	}
	return best, found
}
