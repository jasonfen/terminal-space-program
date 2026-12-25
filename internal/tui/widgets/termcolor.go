package widgets

import "image/color"

// termColor is color.Color under another name: several canvas functions have
// a parameter called color, which would shadow the package.
type termColor = color.Color
