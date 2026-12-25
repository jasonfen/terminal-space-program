package render

// Color is one of the game's colours, "#RRGGBB" or a terminal colour number;
// "" means none. It is our own type because Lip Gloss v2 drops its string
// Color (#1199); convert with lipgloss.Color(c) where a style takes it.
type Color string
