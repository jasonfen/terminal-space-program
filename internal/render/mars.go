package render

// Mars-surface palette. Retained as named colors; the Mars surface
// texture (dark/bright albedo features + polar caps) is now data-driven
// from sol.json (ADR 0024 PR4), replacing the MarsPixelColor shader.
const (
	ColorMarsRust   = Color("#B7553A") // base regolith
	ColorMarsDark   = Color("#7A3422") // dark albedo features
	ColorMarsBright = Color("#D9A07A") // bright high-albedo (Arabia)
	ColorMarsIce    = Color("#F0E8E0") // polar caps (CO₂ frost)
)
