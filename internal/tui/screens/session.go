package screens

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// SessionScreen is the Multiplayer page (v0.27 S6, ADR 0034; ADR 0082): one
// row per player — online state, handle, last-known system/SOI, craft
// count, subspace Δt vs the viewer — plus, for the host and admins, the
// invites (mint / outstanding codes / revoke, the same operations as the
// `serve invite` CLI), one cursor through both. Persistent state gets a
// screen; moments get chips (the orbit canvas shows join/leave).
//
// It renders from w.Session (the serve-layer slate) and returns
// SessionCommands for the App/serve layers to execute — the screen
// itself mutates nothing.
type SessionScreen struct {
	theme Theme
	Head  PageHead
	Port  int // where [h] hosts; 0 is the default, 23234

	cursor int // index into the players list

	inviteCursor int  // index into the invites list (host)
	inInvites    bool // cursor focus: players vs invites section
	inCraftList  bool // cursor focus: selected player's craft sub-list (v0.30 S6)
	craftCursor  int  // index into the selected player's ghost sub-list
	minting      bool // typing a new invite's handle
	mintInput    []rune

	// card is the ask on screen (ADR 0054, #633): disconnect, kick, stop
	// hosting or restart, each a shared Card over the dimmed roster. The App
	// draws it through ActiveCard; the screen keeps the keys and the answer.
	card       *Card
	cardAsk    rosterAsk
	cardPlayer sim.SessionPlayer // the friend a disconnect / kick card names
}

// rosterAsk is which question the roster's card is asking.
type rosterAsk int

const (
	askNone rosterAsk = iota
	askDisconnect
	askKick
	askStopHost
	askRestart
)

// The roster cards' row IDs, what the screen answers on.
const (
	rowDisconnect = "disconnect"
	rowKick       = "kick"
	rowKickPurge  = "kick-and-delete-vessels"
	rowStopHost   = "stop-hosting"
	rowRestart    = "restart"
	rowCancel     = "cancel"
)

func NewSessionScreen(th Theme) *SessionScreen { return &SessionScreen{theme: th} }

// SessionCommandKind enumerates what the screen asks the app to do.
type SessionCommandKind int

const (
	SessionCmdNone SessionCommandKind = iota
	SessionCmdClose
	SessionCmdTargetGhost // aim at Owner/CraftID
	SessionCmdSpectate    // Spectate: camera-follow Owner/CraftID's ghost (v0.28 S6)
	SessionCmdSync        // Sync-to: Auto-Warp to Time (v0.27 S7)
	SessionCmdMint        // mint invite for Handle
	SessionCmdRevoke      // revoke invite Code
	// SessionCmdRemove is the serve layer's plain-kick handler (RemovePlayer);
	// the roster no longer emits it. The App maps SessionCmdKick{Purge:false}
	// onto it until the drop lands (ADR 0054 slice D), the seam D replaces.
	SessionCmdRemove
	SessionCmdDisconnect // disconnect player Fingerprint now; their key stays valid (ADR 0054)
	SessionCmdKick       // kick player Fingerprint; Purge also deletes their vessels (ADR 0054)
	SessionCmdToast      // surface Message
	SessionCmdStartHost  // solo → start hosting (v0.28 S3)
	SessionCmdStopHost   // hosting → stop the listener (v0.28 S3)
	SessionCmdRendezvous // arm a Rendezvous Warp toward Owner's ghost Owner/CraftID (v0.29 S2)
	SessionCmdPromote    // host promotes Fingerprint (guest → admin) (v0.30 S2)
	SessionCmdDemote     // host demotes Fingerprint (admin → guest) (v0.30 S2)
	SessionCmdRestart    // admin drain-and-restart the server (v0.30 S4)
)

// SessionCommand is the screen's finalized action.
type SessionCommand struct {
	Kind        SessionCommandKind
	Owner       string
	CraftID     uint64
	Handle      string
	Code        string
	Fingerprint string
	Message     string
	Time        time.Time // SessionCmdSync: the subspace time to chase
	Purge       bool      // SessionCmdKick: also delete the kicked player's vessels
}

// SessionAdminMsg carries a session-admin intent (mint/revoke/remove,
// or host-only promote/demote) out of the App to the serve-layer
// wrapper, which owns the session store and enforces authorization. In
// single-player nothing handles it — the message is inert.
type SessionAdminMsg struct{ Cmd SessionCommand }

// SessionHostMsg carries a start/stop-hosting intent out of the App to
// the always-present reporting wrapper (v0.28 S3, ADR 0034). Start
// lazily binds the SSH listener; Stop shuts it down. In a build with
// no wrapper (there is always one now) it is inert.
type SessionHostMsg struct{ Start bool }

// SessionRestartMsg carries an admin's drain-and-restart intent out of
// the App to the serve-layer wrapper (v0.30 S4). The wrapper enforces
// authorization, drains connected players, and exits with a marker the
// supervising service manager restarts on. Inert in single-player.
type SessionRestartMsg struct{}

// Reset re-arms the screen for a fresh open.
func (s *SessionScreen) Reset() {
	s.cursor, s.inviteCursor, s.craftCursor = 0, 0, 0
	s.inInvites, s.inCraftList = false, false
	s.minting = false
	s.card, s.cardAsk = nil, askNone
	s.mintInput = nil
}

// CapturingText reports whether the mint input is armed (the App
// skips keyboard-layout normalization while typing literal text).
func (s *SessionScreen) CapturingText() bool { return s.minting }

// HandleKey routes a keypress. w supplies the slate (rows, ghosts for
// targeting).
func (s *SessionScreen) HandleKey(w *sim.World, msg tea.KeyPressMsg) SessionCommand {
	info := w.Session
	if info == nil {
		s.card, s.cardAsk = nil, askNone // the session ended under a card
		// Solo: the screen is the entry point for hosting (v0.28 S3).
		// [h] asks the always-present wrapper to start the listener; the
		// App refuses it for a guest by construction (guestSave gate).
		switch msg.String() {
		case "esc", "O", "q":
			return SessionCommand{Kind: SessionCmdClose}
		case "h", "enter":
			return SessionCommand{Kind: SessionCmdStartHost}
		}
		return SessionCommand{}
	}

	s.normalise(w, info)

	if s.minting {
		switch msg.String() {
		case "enter":
			handle := strings.TrimSpace(string(s.mintInput))
			s.minting, s.mintInput = false, nil
			if handle == "" {
				return SessionCommand{}
			}
			return SessionCommand{Kind: SessionCmdMint, Handle: handle}
		case "esc":
			s.minting, s.mintInput = false, nil
			return SessionCommand{}
		case "backspace":
			if len(s.mintInput) > 0 {
				s.mintInput = s.mintInput[:len(s.mintInput)-1]
			}
			return SessionCommand{}
		default:
			for _, r := range msg.Text {
				if len(s.mintInput) < 24 {
					s.mintInput = append(s.mintInput, r)
				}
			}
			return SessionCommand{}
		}
	}

	// A card swallows every key but its own (the ADR 0052 modal rule): no
	// roster key slips through mid-question.
	if s.card != nil {
		return s.cardKey(msg)
	}

	switch msg.String() {
	case "esc":
		// esc pops the craft sub-list one level before closing the screen
		// (v0.30 S6).
		if s.inCraftList {
			s.inCraftList = false
			return SessionCommand{}
		}
		return SessionCommand{Kind: SessionCmdClose}
	case "q", "O":
		return SessionCommand{Kind: SessionCmdClose}
	case "up", "k":
		s.moveCursor(w, info, -1)
	case "down", "j":
		s.moveCursor(w, info, +1)
	case "tab":
		if info.CanAdminister && !s.inCraftList && len(info.Invites) > 0 {
			s.inInvites = !s.inInvites
		}
	case "t":
		p, ok := s.selectedPlayer(info)
		if !ok {
			return SessionCommand{}
		}
		if p.Fingerprint == info.Self {
			return SessionCommand{Kind: SessionCmdToast, Message: "that's you"}
		}
		g, ok, empty := s.pickGhost(w, p)
		if empty {
			return SessionCommand{Kind: SessionCmdToast, Message: p.Handle + " has no vessels in this system to target"}
		}
		if !ok {
			return SessionCommand{} // 2+ craft: the sub-list is now open — pick one
		}
		return SessionCommand{Kind: SessionCmdTargetGhost, Owner: g.Owner, CraftID: g.CraftID, Handle: p.Handle}
	case "v":
		// Spectate (v0.28 S6, ADR 0034): camera-follow the player's ghost.
		// Absent on your own row — you can't spectate yourself (no ghost of
		// your own exists in the slate anyway). Read-only; reachable by
		// host and guest alike.
		p, ok := s.selectedPlayer(info)
		if !ok || p.Fingerprint == info.Self {
			return SessionCommand{}
		}
		g, ok, empty := s.pickGhost(w, p)
		if empty {
			return SessionCommand{Kind: SessionCmdToast, Message: p.Handle + " has no vessels in this system to spectate"}
		}
		if !ok {
			return SessionCommand{}
		}
		return SessionCommand{Kind: SessionCmdSpectate, Owner: g.Owner, CraftID: g.CraftID, Handle: p.Handle}
	case "w":
		// Rendezvous Warp (v0.29 S2, ADR 0034 v0.29 addendum): arm the
		// cooperative coast to the encounter with this player. Gated like
		// Sync/Spectate — absent on your own row — plus the same-subspace
		// Δt gate: across a real subspace divergence the arm could never
		// couple, so refuse with the actionable fix (Sync first). The
		// per-player gates fire before the craft picker opens.
		p, ok := s.selectedPlayer(info)
		if !ok || p.Fingerprint == info.Self {
			return SessionCommand{}
		}
		if !p.HasReport {
			return SessionCommand{Kind: SessionCmdToast, Message: p.Handle + " has no reported position to rendezvous with"}
		}
		if p.DeltaT > sim.CoWarpSubspaceTolerance || p.DeltaT < -sim.CoWarpSubspaceTolerance {
			return SessionCommand{Kind: SessionCmdToast, Message: p.Handle + " is in another subspace — Sync first, then rendezvous"}
		}
		g, ok, empty := s.pickGhost(w, p)
		if empty {
			return SessionCommand{Kind: SessionCmdToast, Message: p.Handle + " has no vessels in this system to rendezvous with"}
		}
		if !ok {
			return SessionCommand{}
		}
		return SessionCommand{Kind: SessionCmdRendezvous, Owner: g.Owner, CraftID: g.CraftID, Handle: p.Handle}
	case "s":
		// Sync-to (v0.27 S7): forward only — the laggard always comes
		// forward (ADR 0034); someone behind you syncs to you instead.
		p, ok := s.selectedPlayer(info)
		if !ok || p.Fingerprint == info.Self {
			return SessionCommand{}
		}
		if !p.HasReport {
			return SessionCommand{Kind: SessionCmdToast, Message: p.Handle + " has no reported time to sync to"}
		}
		if p.DeltaT <= 0 {
			return SessionCommand{Kind: SessionCmdToast, Message: p.Handle + " is behind you — they sync to you"}
		}
		return SessionCommand{Kind: SessionCmdSync, Owner: p.Fingerprint, Handle: p.Handle, Time: w.Clock.SimTime.Add(p.DeltaT)}
	case "i":
		if info.CanAdminister && !s.inCraftList {
			s.minting = true
			s.mintInput = nil
		}
	case "r":
		if info.CanAdminister && s.inInvites {
			if inv, ok := s.selectedInvite(info); ok {
				return SessionCommand{Kind: SessionCmdRevoke, Code: inv.Code, Handle: inv.Handle}
			}
		}
	case "x", "d":
		// Kick (x) and disconnect (d) are reachable by the host and admins
		// (v0.30 S3), gated per-row by the same guardrail the handler
		// enforces: never self, the host, or (for an admin actor) another
		// admin. Every refusal toasts (v0.30.1) before any card opens, see the
		// note on [p] below.
		k := msg.String()
		verb := map[string]string{"x": "kick", "d": "disconnect"}[k]
		if msg, refused := s.sectionRefusal("[" + k + "] " + verb + "s a player"); refused {
			return toast(msg)
		}
		if !info.CanAdminister {
			return toast("only the host or an admin can " + verb + " players")
		}
		p, ok := s.selectedPlayer(info)
		if !ok {
			break
		}
		if why := dropRefusal(info, p, verb); why != "" {
			return toast(why)
		}
		if k == "d" {
			if !p.Online {
				return toast(p.Handle + " is not connected")
			}
			s.raise(askDisconnect, p, info)
		} else {
			s.raise(askKick, p, info)
		}
	case "p":
		// Host-only delegation (v0.30 S2): promote a guest to admin or
		// demote an admin back to guest. Single-rooted — an admin never
		// gets this.
		//
		// Every rejection path SAYS why (v0.30.1). These gates used to
		// fall through to a bare no-op, which is indistinguishable from a
		// dead key: the first live report of this feature was the host
		// pressing [p] with the cursor still on their own row (where it
		// starts) and concluding the key was broken.
		if msg, refused := s.sectionRefusal("[p] promotes a player"); refused {
			return toast(msg)
		}
		if !info.IsHost {
			return toast("only the host can promote or demote admins")
		}
		if len(info.Players) <= 1 {
			return toast("no one to promote yet — invite a player first")
		}
		p, ok := s.selectedPlayer(info)
		if !ok {
			break
		}
		if p.Fingerprint == info.Self {
			return toast("you can't promote yourself")
		}
		switch p.Role {
		case "guest":
			return SessionCommand{Kind: SessionCmdPromote, Fingerprint: p.Fingerprint, Handle: p.Handle}
		case "admin":
			return SessionCommand{Kind: SessionCmdDemote, Fingerprint: p.Fingerprint, Handle: p.Handle}
		}
	case "h":
		// Host-only stop toggle (v0.28 S3): confirm before dropping
		// guests. Guests never reach this — their slate is never IsHost.
		if info.IsHost && !s.inCraftList {
			s.raise(askStopHost, sim.SessionPlayer{}, info)
		}
	case "f4":
		// Admin server restart (v0.30 S4): drain everyone and exit with a
		// marker the supervisor restarts on. Confirm first (states the
		// drop count). Host and admins; a guest gets the reason (v0.30.1).
		//
		// Moved off `u` in #289: `u` shares a letter with the flight
		// view's `U` undock, and a guest reaching for undock with the
		// roster still open landed on this instead — refused only
		// because they lacked admin. An admin holding the same
		// muscle-memory keystroke would have had nothing but a y/n
		// prompt between a mis-press and drain-and-restart. The
		// decision (issue #289): no irreversible admin action may
		// share a letter with any flight verb, case-insensitively — and
		// every letter a-z is already claimed by some flight binding
		// (upper or lower case), so the fix moves restart onto a
		// function key instead of hunting for a free letter. The y/n
		// confirm below stays as the second line of defense, not the
		// first.
		if s.inCraftList {
			return toast("close the vessel list first — [esc]")
		}
		if !info.CanAdminister {
			return toast("only the host or an admin can restart the server")
		}
		s.raise(askRestart, sim.SessionPlayer{}, info)
	}
	return SessionCommand{}
}

// normalise keeps the cursor on a row that exists: the slate moves under it.
func (s *SessionScreen) normalise(w *sim.World, info *sim.SessionInfo) {
	// Revoking the last invite under the cursor must not strand it (review
	// follow-up).
	if s.inInvites && (!info.CanAdminister || len(info.Invites) == 0) {
		s.inInvites = false
	}
	s.cursor = clamp(s.cursor, 0, len(info.Players)-1)
	s.inviteCursor = clamp(s.inviteCursor, 0, len(info.Invites)-1)

	// If the selected player's targetable ghosts vanished (they landed the
	// craft or left the system between ticks), pop the sub-list so keys can't
	// strand on an empty picker (v0.30 S6). A slate that merely SHRANK clamps
	// instead (S7 review).
	if s.inCraftList {
		p, ok := s.selectedPlayer(info)
		n := 0
		if ok {
			n = len(playerGhosts(w, p.Fingerprint))
		}
		if n == 0 {
			s.inCraftList = false
		} else {
			s.craftCursor = clamp(s.craftCursor, 0, n-1)
		}
	}
}

// Wheel moves the cursor; a card or a half-typed handle holds it.
func (s *SessionScreen) Wheel(w *sim.World, delta int) {
	info := w.Session
	if info == nil || s.card != nil || s.minting {
		return
	}
	s.normalise(w, info)
	s.moveCursor(w, info, delta)
}

// moveCursor steps the one cursor: down off the last player is the first
// invite, up off the first invite is the last player.
func (s *SessionScreen) moveCursor(w *sim.World, info *sim.SessionInfo, d int) {
	if s.inCraftList {
		if p, ok := s.selectedPlayer(info); ok {
			n := len(playerGhosts(w, p.Fingerprint))
			s.craftCursor = clamp(s.craftCursor+d, 0, n-1)
		}
		return
	}
	if s.inInvites {
		if s.inviteCursor+d < 0 {
			s.inInvites, s.cursor = false, len(info.Players)-1
			return
		}
		s.inviteCursor = clamp(s.inviteCursor+d, 0, len(info.Invites)-1)
		return
	}
	if info.CanAdminister && len(info.Invites) > 0 && s.cursor+d >= len(info.Players) {
		s.inInvites, s.inviteCursor = true, 0
		return
	}
	s.cursor = clamp(s.cursor+d, 0, len(info.Players)-1)
}

// playerGhosts returns the viewer's ghost-slate entries owned by the
// given fingerprint, in slate order (v0.30 S6). The slate is already
// filtered to non-landed craft in the viewer's current system by the
// relay layer, so this is the set of the player's targetable craft.
func playerGhosts(w *sim.World, fingerprint string) []sim.Ghost {
	var out []sim.Ghost
	for _, g := range w.Ghosts {
		if g.Owner == fingerprint {
			out = append(out, g)
		}
	}
	return out
}

// pickGhost resolves which of a player's ghosted craft a t/v/w verb acts
// on (v0.30 S6, #220). With exactly one targetable ghost it returns it
// for a single-keystroke action. With two or more, and the sub-list not
// yet open, it opens the craft picker and returns ok=false (no action
// this press); a subsequent verb, with the sub-list open, returns the
// highlighted craft. With none it returns empty=true so the caller can
// toast the right "no craft here" message.
func (s *SessionScreen) pickGhost(w *sim.World, p sim.SessionPlayer) (g sim.Ghost, ok, empty bool) {
	ghosts := playerGhosts(w, p.Fingerprint)
	if len(ghosts) == 0 {
		return sim.Ghost{}, false, true
	}
	if s.inCraftList {
		if s.craftCursor < 0 || s.craftCursor >= len(ghosts) {
			return sim.Ghost{}, false, false
		}
		return ghosts[s.craftCursor], true, false
	}
	if len(ghosts) == 1 {
		return ghosts[0], true, false
	}
	// Opening the picker takes focus off the invites pane (S7 review).
	// t/v/w act on the player row from either section, but the sub-list
	// only renders when the invites pane isn't focused — so opening it
	// without this left the screen in an invisible picker mode where j/k
	// drove a craft cursor the player could not see.
	s.inInvites = false
	s.inCraftList, s.craftCursor = true, 0
	return sim.Ghost{}, false, false
}

func (s *SessionScreen) selectedPlayer(info *sim.SessionInfo) (sim.SessionPlayer, bool) {
	if s.cursor < 0 || s.cursor >= len(info.Players) {
		return sim.SessionPlayer{}, false
	}
	return info.Players[s.cursor], true
}

func (s *SessionScreen) selectedInvite(info *sim.SessionInfo) (sim.SessionInvite, bool) {
	if s.inviteCursor < 0 || s.inviteCursor >= len(info.Invites) {
		return sim.SessionInvite{}, false
	}
	return info.Invites[s.inviteCursor], true
}

// toast is the screen's "refused, and here's why" reply. Every admin-key
// rejection returns one (v0.30.1): the keys are gated by capability AND
// by which row the cursor is on, so a bare no-op leaves the player unable
// to tell a refusal from a broken key.
func toast(msg string) SessionCommand {
	return SessionCommand{Kind: SessionCmdToast, Message: msg}
}

// sectionRefusal reports whether a row-action key should be refused
// because the cursor isn't on a player row at all — the craft picker or
// the invites pane has focus. what names the key for the message, e.g.
// "[x] removes a player".
func (s *SessionScreen) sectionRefusal(what string) (string, bool) {
	if s.inCraftList {
		return "close the vessel list first — [esc]", true
	}
	if s.inInvites {
		return what + " — [tab] back to the roster", true
	}
	return "", false
}

// dropRefusal mirrors sessiondir.MayRemove for UI gating (v0.30 S3),
// returning the reason a row can't be disconnected or kicked (verb) or ""
// when it can. The handler re-checks authoritatively; this exists so the
// screen can say why instead of dangling a key that silently no-ops. Assumes
// the viewer already carries the admin capability.
func dropRefusal(info *sim.SessionInfo, p sim.SessionPlayer, verb string) string {
	if p.Fingerprint == info.Self {
		return "you can't " + verb + " yourself"
	}
	if p.Role == "host" {
		return "you can't " + verb + " the host"
	}
	// An admin (can administer but isn't the host) can't drop another admin.
	if !info.IsHost && p.Role == "admin" {
		return "only the host can " + verb + " an admin"
	}
	return ""
}

// releasesPageURL is where an install without adopt tooling is pointed
// to update manually (v0.30 S5).
const releasesPageURL = "github.com/jasonfen/terminal-space-program/releases"

// adopting reports whether the [u] restart should be framed as adopting
// an available release: a newer version exists AND the supervisor
// signalled adopt-capability. Absent either, [u] is a plain restart and
// the readout points at the manual update path — the UI never offers an
// update it can't perform.
func adopting(info *sim.SessionInfo) bool {
	return info.AvailableVersion != "" && info.AdoptCapable
}

// restartKeyLabel is the footer label for [F4] — "restart to adopt vX"
// when adopting, else a plain "restart server". Moved off `u` in #289
// (see the case "f4" comment in HandleKey for why).
func restartKeyLabel(info *sim.SessionInfo) string {
	if adopting(info) {
		return "[F4] restart to adopt " + displayVer(info.AvailableVersion)
	}
	return "[F4] restart server"
}

// plural is "1 guest" / "2 guests".
func plural(n int, one string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func cardYes(id, label string) CardRow {
	return CardRow{ID: id, Label: label, Key: "y", Letters: []string{"y", "Y"}}
}

func cardOut() CardRow {
	return CardRow{ID: rowCancel, Label: "cancel", Key: "n  esc", Letters: []string{"n", "N", "esc"}, Out: true}
}

// raise opens the roster's card for ask on p (ignored for stop hosting and
// restart). Every card opens on its first row: each verb keeps every save and
// vessel, and an action row still asks once more (call 1).
func (s *SessionScreen) raise(ask rosterAsk, p sim.SessionPlayer, info *sim.SessionInfo) {
	s.cardAsk, s.cardPlayer = ask, p
	th := s.theme
	switch ask {
	case askDisconnect:
		s.card = NewCard(th, "Disconnect "+p.Handle+"?", playerNote(info, p),
			[]CardRow{cardYes(rowDisconnect, "disconnect"), cardOut()}, 0)
	case askKick:
		// The delete row has no letter: it takes down and enter, and is never
		// refused or greyed, docked or not (Jason 2026-10-12, conflict 3).
		s.card = NewCard(th, "Kick "+p.Handle+"?", playerNote(info, p), []CardRow{
			cardYes(rowKick, "kick"),
			{ID: rowKickPurge, Label: "kick and delete vessels"},
			cardOut(),
		}, 0)
	case askStopHost:
		s.card = NewCard(th, "Stop hosting?",
			fmt.Sprintf("drops %s, their progress is saved", plural(onlineGuests(info), "guest")),
			[]CardRow{cardYes(rowStopHost, "stop hosting"), cardOut()}, 0)
	case askRestart:
		title := "Restart the server?"
		if adopting(info) {
			title = "Restart to adopt " + displayVer(info.AvailableVersion) + "?"
		}
		s.card = NewCard(th, title,
			fmt.Sprintf("drops %s, they reconnect; progress is saved", plural(onlineGuests(info), "player")),
			[]CardRow{cardYes(rowRestart, "restart"), cardOut()}, 0)
	}
}

// playerNote is the one-line note a disconnect or kick card carries when the
// friend is docked with the viewer or in a rendezvous with them, and "" when
// there is nothing to add (ADR 0054: the rows say the rest).
func playerNote(info *sim.SessionInfo, p sim.SessionPlayer) string {
	switch {
	case p.DockedGuest:
		return "they are docked with you: the dock stands until you release it"
	case p.WantsRendezvous || p.RendezvousOut:
		self := "you"
		for _, q := range info.Players {
			if q.Fingerprint == info.Self {
				self = q.Handle
			}
		}
		return "in a rendezvous with " + self + ": it is cancelled"
	}
	return ""
}

// ActiveCard is the ask on screen, or nil. The App composites it over the
// dimmed roster and routes clicks to it (the generic screen-card hook).
func (s *SessionScreen) ActiveCard() *Card { return s.card }

// cardKey answers the card that is up: ↑/↓ (and j/k) move the ▸, enter picks
// the highlighted row, each row's own letters pick it directly, and every
// other key is swallowed.
func (s *SessionScreen) cardKey(msg tea.KeyPressMsg) SessionCommand {
	switch k := msg.String(); k {
	case "up", "k":
		s.card.Up()
	case "down", "j":
		s.card.Down()
	case "enter":
		return s.cardPicked(s.card.Enter())
	default:
		if row, done, ok := s.card.Letter(k); ok {
			return s.cardPicked(row, done)
		}
	}
	return SessionCommand{}
}

// cardPicked runs a pick's result: nothing yet when the card only moved to
// its second step; otherwise the card closes and the answer is returned.
func (s *SessionScreen) cardPicked(row int, done bool) SessionCommand {
	if !done {
		return SessionCommand{}
	}
	id, p := s.card.RowID(row), s.cardPlayer
	s.card, s.cardAsk = nil, askNone
	switch id {
	case rowDisconnect:
		return SessionCommand{Kind: SessionCmdDisconnect, Fingerprint: p.Fingerprint, Handle: p.Handle}
	case rowKick, rowKickPurge:
		return SessionCommand{Kind: SessionCmdKick, Fingerprint: p.Fingerprint, Handle: p.Handle, Purge: id == rowKickPurge}
	case rowStopHost:
		return SessionCommand{Kind: SessionCmdStopHost}
	case rowRestart:
		return SessionCommand{Kind: SessionCmdRestart}
	}
	return SessionCommand{}
}

// displayVer normalises a version string for display: a numeric SemVer
// gets a leading "v" (release ldflags strip it); a non-numeric build
// string like "dev" is shown as-is.
func displayVer(v string) string {
	if v == "" {
		return v
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

// onlineGuests counts online roster members other than the viewer
// (the host) — the population a stop-hosting drops (v0.28 S3).
func onlineGuests(info *sim.SessionInfo) int {
	n := 0
	for _, p := range info.Players {
		if p.Online && p.Fingerprint != info.Self {
			n++
		}
	}
	return n
}

// Fixed-width table columns for the roster and the invites list
// (v0.30.1). Laid out in TERMINAL CELLS, not bytes: the name cell
// carries styled tags, and the cursor marker (▸) and presence dots
// (●/○) are multi-byte runes — so fmt's %-Ns, which counts bytes,
// cannot lay this out. Promoting a player used to visibly shift every
// column after the name because the styled "(admin)" tag spent its
// invisible ANSI bytes out of the column budget.
const (
	colName         = 34
	colWhere        = 16
	colCraft        = 18
	colRange        = 10
	colInviteCode   = 12
	colInviteHandle = 20
)

// vesselNoun returns "vessel" for a count of exactly one and "vessels"
// otherwise ("vessel" is not its own plural, unlike "craft").
func vesselNoun(n int) string {
	if n == 1 {
		return "vessel"
	}
	return "vessels"
}

// padStyled pads cell with spaces to exactly w terminal cells,
// measuring display width so ANSI escapes and multi-byte runes don't
// skew it. Unlike the Saves screen's padCell it neither truncates nor
// appends a gap, because the roster's name cell arrives already styled
// — truncation happens on the plain text first, via truncWidth.
func padStyled(cell string, w int) string {
	if pad := w - lipgloss.Width(cell); pad > 0 {
		return cell + strings.Repeat(" ", pad)
	}
	return cell
}

// nameCell renders "handle (tag, tag)" into exactly w cells, with the
// tags dimmed. The handle owns the budget and the tags take what's
// left, so a long handle costs its own tags rather than the table's
// alignment.
func (s *SessionScreen) nameCell(handle string, tags []string, w int) string {
	if len(tags) == 0 {
		return padStyled(truncWidth(handle, w), w)
	}
	suffix := " (" + strings.Join(tags, ", ") + ")"
	hw := lipgloss.Width(handle)
	if hw+lipgloss.Width(suffix) > w {
		if hw >= w {
			return padStyled(truncWidth(handle, w), w)
		}
		suffix = truncWidth(suffix, w-hw)
	}
	return padStyled(handle+s.theme.Dim.Render(suffix), w)
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Render draws the page. width x height is the whole screen.
func (s *SessionScreen) Render(w *sim.World, width, height int) string {
	title := s.theme.Title.Render("Multiplayer")
	info := w.Session
	if info == nil {
		s.card, s.cardAsk = nil, askNone // the session ended under a card
		body := renderList(s.theme, []listRow{
			{text: padCells("Start hosting", 21), note: fmt.Sprintf("accept ssh guests on this machine, port %d", cmp.Or(s.Port, 23234))},
		}, 0, 1)
		// Half of multiplayer is being a guest: name the connect step.
		body = append(body, "",
			s.theme.Dim.Render("  To join a game, leave this one and run:  ssh -p 23234 <their host>"),
			s.theme.Dim.Render("  Then type the invite code they gave you."))
		return openPage(s.theme, width, height, s.Head, title, "not in a session", body,
			[]keyHint{{"enter", "start hosting"}, {"esc", s.Head.Back}})
	}
	s.normalise(w, info)

	role := "joined"
	switch {
	case info.IsHost:
		role = "hosting"
	case info.CanAdminister:
		role = "admin"
	}
	fact := role + " · " + plural(len(info.Players), "player")
	if info.CanAdminister {
		fact += " · " + plural(len(info.Invites), "invite")
	}

	main, asks := s.keys(w, info)
	// The keys that ask first sit on their own amber line (GK Q1, #589).
	var above []string
	avail := width - 2*pageMargin
	if len(asks) > 0 {
		for _, ln := range wrapFooterHints("asks first:  "+strings.Join(asks, "  "), avail) {
			above = append(above, strings.Repeat(" ", pageMargin)+s.theme.Warning.Render(ln))
		}
	}
	for len(main) > 0 {
		n := len(main)
		for n > 1 && lipgloss.Width(keyLine(s.theme, main[:n])) > avail {
			n--
		}
		if n == len(main) {
			break
		}
		above = append(above, strings.Repeat(" ", pageMargin)+keyLine(s.theme, main[:n]))
		main = main[n:]
	}

	rows, cursor := s.rows(w, info)
	body := renderList(s.theme, rows, cursor, pageBodyHeight(height)-len(above))
	return openPage(s.theme, width, height, s.Head, title, fact, body, main, above...)
}

// keys is the key line for the highlighted row: the keys that act on it plus
// the page's own, and apart from them the ones that open a card first
// (ADR 0054). Every other key still answers as it did.
func (s *SessionScreen) keys(w *sim.World, info *sim.SessionInfo) (main []keyHint, asks []string) {
	main = []keyHint{{"↑/↓", "move"}}
	add := func(ok bool, key, act string) {
		if ok {
			main = append(main, keyHint{key, act})
		}
	}
	p, ok := s.selectedPlayer(info)
	onPlayer := ok && !s.inInvites
	if onPlayer && p.Fingerprint != info.Self {
		here := len(playerGhosts(w, p.Fingerprint)) > 0
		add(here, "t", "target vessel")
		add(here, "v", "spectate")
		add(p.HasReport && p.DeltaT > 0, "s", "sync-to")
		add(here && p.HasReport && p.DeltaT.Abs() <= sim.CoWarpSubspaceTolerance, "w", "rendezvous warp")
		if info.IsHost && !s.inCraftList {
			add(p.Role == "guest", "p", "promote")
			add(p.Role == "admin", "p", "demote")
		}
	}
	add(s.inInvites, "r", "revoke code")
	if s.inCraftList {
		add(true, "esc", "close the list")
	} else {
		add(info.CanAdminister, "i", "invite")
		if info.CanAdminister && len(info.Invites) > 0 {
			other := "invites"
			if s.inInvites {
				other = "players"
			}
			add(true, "tab", other)
		}
		add(true, "esc", s.Head.Back)
	}
	if s.minting {
		return []keyHint{{"type", "a handle"}, {"enter", "invite"}, {"esc", "cancel"}}, nil
	}

	if info.CanAdminister && onPlayer && !s.inCraftList {
		if dropRefusal(info, p, "disconnect") == "" {
			if p.Online {
				asks = append(asks, "[d] disconnect")
			}
			asks = append(asks, "[x] kick (new invite to return)")
		}
	}
	if info.CanAdminister && !s.inCraftList {
		asks = append(asks, restartKeyLabel(info))
	}
	if info.IsHost && !s.inCraftList {
		asks = append(asks, "[h] stop hosting")
	}
	return main, asks
}

// rows is the page's list: players (the open craft picker under one), invites,
// then the standing notes. The cursor's row is plain, so all of it lights.
func (s *SessionScreen) rows(w *sim.World, info *sim.SessionInfo) (rows []listRow, cursor int) {
	head := func(text string) { rows = append(rows, listRow{head: true, text: text}) }
	row := func(on bool, text string) {
		if on {
			cursor, text = len(rows), ansi.Strip(text)
		}
		rows = append(rows, listRow{text: text})
	}
	head("    " +
		padStyled("PLAYER", colName) + " " +
		padStyled("LOCATION", colWhere) + " " +
		padStyled("VESSEL", colCraft) + " " +
		padStyled("RANGE", colRange) + " TIME")
	for i, p := range info.Players {
		onThis := !s.inInvites && i == s.cursor
		row(onThis && !s.inCraftList, s.playerLine(w, info, p))
		// Craft picker (v0.30 S6): their targetable ghosts, with its own cursor.
		if onThis && s.inCraftList {
			for gi, g := range playerGhosts(w, p.Fingerprint) {
				glyph := g.Glyph
				if glyph == "" {
					glyph = "·"
				}
				row(gi == s.craftCursor, "    "+glyph+" "+s.theme.Dim.Render(g.Name))
			}
		}
	}

	if info.CanAdminister {
		head("")
		head("  Invites")
		if len(info.Invites) == 0 && !s.minting {
			head("    no outstanding codes, [i] to mint one")
		} else {
			head("    " + padStyled("CODE", colInviteCode) + " " + padStyled("HANDLE", colInviteHandle) + " AGE")
		}
		for i, inv := range info.Invites {
			row(s.inInvites && !s.minting && i == s.inviteCursor, "  "+
				padStyled(truncWidth(inv.Code, colInviteCode), colInviteCode)+" "+
				padStyled(truncWidth(inv.Handle, colInviteHandle), colInviteHandle)+" "+
				s.theme.Dim.Render(readout.Duration(inv.Age)+" old"))
		}
		if s.minting {
			// The handle is typed in the row where the invite will appear.
			cursor = len(rows)
			rows = append(rows, listRow{action: true, text: "  " + padStyled("", colInviteCode) + " " + string(s.mintInput) + "▌"})
		}
	}

	head("")
	// The neighbourhood rule where the ranges are read (ADR 0037 §5), quoted
	// from the sim's own gate constants.
	head(fmt.Sprintf("  warps lock together inside %s when you're closing slower than %s",
		readout.Distance(sim.CoWarpCoupleRangeM), readout.Speed(sim.CoWarpCoupleSpeedMs)))
	// Version surface (v0.30 S5): the UI never offers an update it can't
	// perform.
	if info.RunningVersion != "" {
		line := "  running " + displayVer(info.RunningVersion)
		if info.AvailableVersion != "" {
			line += " · update available: " + displayVer(info.AvailableVersion)
		}
		head(line)
		if info.AvailableVersion != "" && !info.AdoptCapable {
			head("  update manually: " + releasesPageURL)
		}
	}
	return rows, cursor
}

// playerLine is one roster row, dot and columns.
func (s *SessionScreen) playerLine(w *sim.World, info *sim.SessionInfo, p sim.SessionPlayer) string {
	dot := s.theme.Dim.Render("○")
	if p.Online {
		dot = s.theme.Primary.Render("●")
	}
	// Away (ADR 0036 S5): connected and still simulating, but nobody at
	// the controls. Half-filled between online and offline, because that
	// is exactly where the state sits — and dimmed, since the thing the
	// reader needs to know is that this player will not answer.
	if p.Away {
		dot = s.theme.Dim.Render("◐")
	}
	var tags []string
	switch p.Role {
	case "host":
		tags = append(tags, "host")
	case "admin":
		tags = append(tags, "admin")
	}
	if p.Fingerprint == info.Self {
		tags = append(tags, "you")
	}
	if p.Away {
		tags = append(tags, "away") // ADR 0036 S5: the glyph alone is too subtle to carry it
	}
	if p.DockedGuest {
		tags = append(tags, "docked") // v0.28 S5: live — docked to another player's stack
	}
	// Rendezvous Warp arm markers (v0.29 S2): who's waiting on whom.
	if p.WantsRendezvous {
		tags = append(tags, "wants rendezvous")
	}
	if p.RendezvousOut {
		tags = append(tags, "rendezvous armed")
	}
	where := "—"
	if p.System != "" {
		where = p.System
		if p.Primary != "" {
			where += "/" + p.Primary
		}
	}
	// Craft count: the reported total can include landed / other-
	// system craft the viewer can't target. When the player is in the
	// viewer's system and fewer craft are targetable here than reported,
	// spell out the targetable-here count so "%d craft" doesn't mislead
	// (v0.30 S6 trap). Other-system players read from the system column.
	// Never on your own row (v0.30.1): the ghost slate excludes the
	// viewer by construction — you don't ghost yourself — so the count
	// would always read "(0 here)". It measures what YOU can target,
	// which is meaningless pointed at yourself.
	// With no live report there is no count to state (#297): rendering
	// the zero value turned "hasn't connected since the server started"
	// into "their fleet is empty" — read, minutes after a fleet-reset
	// deploy, as the reset having wiped everyone. LOCATION already falls
	// back to "—" on the same row; the count mirrors it.
	here := len(playerGhosts(w, p.Fingerprint))
	craft := "—"
	switch {
	case !p.HasReport:
	case p.Fingerprint != info.Self && p.System != "" && p.System == w.System().Name && here < p.CraftCount:
		craft = fmt.Sprintf("%d %s (%d here)", p.CraftCount, vesselNoun(p.CraftCount), here)
	default:
		craft = fmt.Sprintf("%d %s", p.CraftCount, vesselNoun(p.CraftCount))
	}
	// RANGE (ADR 0037 §5): the live distance to their nearest craft in
	// your SOI, so the warp-lock neighbourhood is a number you watch
	// close rather than a line you cross blind. Blank — never "0 m" —
	// when there is nothing to measure, mirroring the CRAFT and
	// LOCATION columns' honesty about missing reports (#297).
	rangeCell := "—"
	if p.HasRange && p.Fingerprint != info.Self {
		rangeCell = readout.Distance(p.RangeM)
		if p.RangeM <= sim.CoWarpCoupleRangeM {
			rangeCell = s.theme.Primary.Render(rangeCell)
		}
	}
	return dot + " " +
		s.nameCell(p.Handle, tags, colName) + " " +
		padStyled(where, colWhere) + " " +
		padStyled(craft, colCraft) + " " +
		padStyled(rangeCell, colRange) + " " +
		formatDeltaT(p, info.Self == p.Fingerprint)
}

// splitLines splits a built block into lines, dropping the trailing newline.
func splitLines(text string) []string {
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

// formatDeltaT renders the subspace gap: "+2d4h ahead", "-3h12m
// behind", "in sync" inside a couple of seconds.
func formatDeltaT(p sim.SessionPlayer, isSelf bool) string {
	if isSelf {
		return ""
	}
	if !p.HasReport {
		return "—"
	}
	d := p.DeltaT
	if d > -2*time.Second && d < 2*time.Second {
		return "in sync"
	}
	if d > 0 {
		return "+" + readout.Duration(d) + " ahead"
	}
	return "-" + readout.Duration(-d) + " behind"
}
