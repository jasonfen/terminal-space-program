# Multiplayer (ssh)

Terminal Space Program hosts a shared session straight from your own game.
Guests join over ssh from any terminal; there is no separate server binary.
This page is the long version. The [README](../README.md#multiplayer-ssh)
has the three-command summary, and [controls.md](controls.md#global) lists
every key on the Multiplayer page.

## Hosting

```bash
terminal-space-program --serve                 # play AND accept guests (port 23234)
terminal-space-program serve invite dave       # mint a one-time invite code
terminal-space-program serve promote dave      # make a guest an admin (demote to undo)
terminal-space-program serve roster             # list handles and roles
ssh -p 23234 your-host                         # guests join from any terminal
```

You can also start hosting from inside a running game, with no restart and no
`--serve`: open `O` Multiplayer and press `enter` (or `h`). Press it again to stop,
which drops guests but keeps everyone's progress.

Running the session lives on that roster too. The host mints (`i`) and revokes
(`r`) invite codes and removes players (`x`), and can share the load: `p`
promotes a player to **admin**, who then handles invites and removals without
being able to promote anyone else, remove another admin, or remove the host.

`F4` restarts the server: everyone is warned, drained with their progress
saved, and reconnects a moment later. On a box set up to self-update, the same
key adopts a newer release when one is published. It is deliberately a function
key, not a letter: no irreversible admin action shares a key with a flight verb.

## Joining

Guests enroll once with the invite code (their ssh key becomes their identity)
and get their own persistent space program on the host's machine. Each player's
save lives on the host, so you can come back from any terminal.

## Independent time

Everyone warps time **independently**. Other players appear as dim "ghost"
vessels, with their orbits drawn on your map, evaluated at *your* clock, and
the `O` Multiplayer page shows who's ahead or behind.

From that roster:

- `t` targets one of their vessels. With more than one in your system it opens
  a picker so you aim at the right vessel.
- `s` **sync-warps** you forward to a player's time to fly formation. Sync is
  forward only; a player behind you syncs to you.
- `v` **spectates** a player, fitting the camera to their ghost orbit and
  following it so you can watch their burns play out. Warp clamps, planted
  burns, and SOI transitions are all honored en route.

## Rendezvous warp

Closing the distance takes orbits of coasting, so warp there *together*.
`w` on a player's roster row **agrees to rendezvous with them** — you don't need a
predicted encounter first. If K's rendezvous nudge or the Rendezvous Planner
already has a burn queued toward them, `w` commits to where it leads,
however far out; otherwise it commits to whatever the current courses
turn up inside the next 4 hours; and if neither finds anything, it still
arms — a standing agreement with no plan yet. They get a persistent
prompt on their main screen (`y` joins), and from that moment your warps
are rate-locked. Once there's a committed encounter, warping runs the
pair all the way to it, planted burns firing en route; the `RENDEZVOUS`
block names the rendezvous orbit when one was planted (their orbit / your
orbit / the crossing) and how many laps.

Either side cancels with `/`, and only with `/`: the manual warp keys and the
auto-warp toggle (`;` / `[»Burn]`) are inert while the coast runs (it owns the
rate), so a stray `.` or `;` can't tear the rendezvous down. If the encounter
drifts off the committed approach mid-coast, a warning chip says so. You arrive
at closest approach at 1x, already coupled, and slide straight into the final
approach.

### The terminal phase

The agreement doesn't end at arrival. Arriving hands the vessel back so you
can brake at closest approach, but the two of you stay time-locked through the
whole terminal phase (the burns, the waiting, the last few hundred metres) so
nobody has to sit at 1x while the other lines up.

In that phase the player who *proposed* the rendezvous flies the pair's clock.
Whoever joined rides copilot, and can brake the pair (`,`) or release back to
following (`.`) but never push it faster. Either side burning holds you both
at the burn cap. The `RENDEZVOUS` block on the map always says whose clock
you're on and what's holding it, so a warp key that does nothing always
explains itself.

It ends when you dock, or when either of you presses `/`. Flying 100 km wide
to set up a better approach won't drop it.

## Proximity coupling

Proximity does the rest for players with no agreement. Come within 35 km of a
player you're synced with, closing slower than 100 m/s, and your time-warp
**couples** to theirs, so neither can skip ahead during the approach. A
`TIME LOCK` line says who and at what rate. The Multiplayer page's `RANGE`
column shows how close you already are.

## Docking to a friend

Docking to a friend's vessel is flown exactly like a local dock (see
[Docking](controls.md#docking)): you are the approacher, their hull and port
are drawn from what they last reported, and the same three numbers decide
(ports within 0.5 m, under 0.1 m/s, noses within 4°). Then the five-second
magnet closes the last half metre.

- Your friend is not asked. They see your hull and port on their own
  Proximity view and keep their hold; only your vessel moves.
- Exactly one of you is the approacher, and the host decides it the same way
  for both seats: whoever is the rendezvous initiator, else whoever has the
  other's vessel targeted (`t`), else the lower fingerprint. Only the
  approacher's chip reads `capturing`; the other vessel is never moved or
  turned, and ends up docked to the approacher's vessel. Target your friend
  before you close in, so the pull is yours.
- Both seats run at 1x while you are in the pull, since co-warp takes the
  slower of the two.
- If their report carries no hull (an older client), their vessel draws as a
  diamond, reads `port: unknown` and cannot be captured.
- A bump off a friend's hull pushes only you; they feel nothing and are not
  told.
- The dock itself is filed with the host when the pull completes, not when the
  gate first holds.

## Docking across players

Dock your vessel to theirs and you fly one shared stack.

- The guest can `U` **undock** their own component at any time.
- On a stack with a friend docked, the pilot's `U` opens the same list as on
  any docked stack: the friend's vessel row releases it, the pilot's own rows
  say the friend releases a shared stack from their seat. Side visitors of the
  pilot's own (a tug on radial 1) stay docked through the friend's dock, an
  undock, a reconnect and a host restart.
- The pilot can hand the whole stack over with `J` **transfer control**. It
  is refused if the partner isn't in the session; someone has to be there to
  take the stick.
- Nobody ever gets stuck. The pilot's `U` releases a partner's vessel even if
  they've disconnected, and it's waiting for them, safed, when they come back.
  If the pilot is the one who's gone, the guest docked to their vessel can press
  `J` to take the stick themselves. An empty seat needs nobody's permission.
- After an undock, the pair is held apart even once you settle back into the
  docking gate, so a stray touch doesn't silently re-fuse two vessels you
  meant to keep apart. The dock-gate ring in Proximity View (`G`) shows amber
  while it's held. Backing the ports more than 5 m apart, or waiting it out, releases the hold;
  pressing `alt+u` re-arms right where you are.

## Chat

Coordinate it all without leaving the sim: `~` opens **chat** on the flight
view. Type and press `enter` to broadcast to the session; a leading `@handle`
sends a private line. `tab` completes the handle against who's online, and a
typo refuses to send rather than broadcasting by accident.

The sim keeps running while you type, `esc` bails, and messages ride the map
as transient chips for ~30 seconds. Chat is live coordination, not a message
board: nothing is stored, and it never depends on your vessel's CommNet link.
