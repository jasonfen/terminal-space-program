# NOTICE

`terminal-space-program` incorporates or is inspired by the following third-party work:

## Code lifted (with attribution, MIT-licensed)

- **[github.com/furan917/go-solar-system](https://github.com/furan917/go-solar-system)** —
  architectural foundation. Specifically: the `Calculator` interface and its
  `SolarSystemCalculator` / `GenericCalculator` / `ExactCalculator` implementations,
  the `CelestialBody` struct with full Keplerian orbital elements, and the
  bundled system data (Alpha Centauri, TRAPPIST-1, Kepler-452; `sol.json` is
  original to this repo). Lifted at upstream commit
  [`e632e6e`](https://github.com/furan917/go-solar-system/commit/e632e6e11729529fb13e0120ef1186c89b8f0824).
  Licensed MIT © 2025 Francis. MIT header preserved on each lifted file. Its license:

  > MIT License
  >
  > Copyright (c) 2025 Francis
  >
  > Permission is hereby granted, free of charge, to any person obtaining a copy
  > of this software and associated documentation files (the "Software"), to deal
  > in the Software without restriction, including without limitation the rights
  > to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
  > copies of the Software, and to permit persons to whom the Software is
  > furnished to do so, subject to the following conditions:
  >
  > The above copyright notice and this permission notice shall be included in all
  > copies or substantial portions of the Software.
  >
  > THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
  > IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
  > FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
  > AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
  > LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
  > OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
  > SOFTWARE.

## Design / visual inspiration (no code lifted)

- **[github.com/Cladamos/solcl](https://github.com/Cladamos/solcl)** — Bubble Tea
  MVC structure and drawille braille rendering aesthetic.
- **[github.com/charmbracelet/bubbletea](https://github.com/charmbracelet/bubbletea)** —
  TUI framework (runtime dependency).
- **[github.com/charmbracelet/lipgloss](https://github.com/charmbracelet/lipgloss)** —
  terminal styling (runtime dependency).
- **`jellyshell`** — contextual help footer pattern.

## Data (public domain, credit requested)

- **Earth surface map**: NASA Earth Observatory, Blue Marble.
- **Moon surface map**: NASA Scientific Visualization Studio / Lunar Reconnaissance
  Orbiter Camera, CGI Moon Kit.
- **Mars surface map**: USGS Astrogeology Science Center, Viking MDIM 2.1 colour mosaic.

Each is reduced to the game's palette by `tools/genmaps` (source URLs in its header).

- **Moon heights**: NASA Scientific Visualization Studio, CGI Moon Kit, from the Lunar
  Reconnaissance Orbiter's LOLA.
- **Mars heights**: Mars Global Surveyor MOLA MEGDR, NASA PDS Geosciences Node.
- **Earth heights**: NOAA National Geophysical Data Center, ETOPO5.

Each is reduced to a small height map by `tools/genheights` (source URLs in its header).

## Original work

Everything under `internal/physics/`, `internal/spacecraft/`, `internal/planner/`,
`internal/tui/`, `internal/sim/`, and `cmd/` is original to this repository,
© 2026 jasonfen, licensed AGPL-3.0-only (see `LICENSE`). Releases up to v0.77.2 were
licensed MIT, and those copies stay MIT.
