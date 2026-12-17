package spacecraft

import (
	"encoding/json"
	"fmt"
)

// PartShape is the outside of a part as the turned hull draws it (ADR 0080
// decision 2). The numbers are written by hand from published drawings and
// photographs, never guessed: where nothing is published, the piece is left out.
// The empty shape is a plain cylinder.
type PartShape struct {
	// Source names where the numbers come from.
	Source string `json:"source,omitempty"`
	// Outline is the side of the hull from the tail up, as [z, r] points: z a
	// fraction of the part's drawn length, r a fraction of its hull radius.
	Outline [][2]float64 `json:"outline,omitempty"`
	// Bands paint part of the hull another colour.
	Bands []ShapeBand `json:"bands,omitempty"`
	// Pieces are the visible parts outside (or below) the outline.
	Pieces []ShapePiece `json:"pieces,omitempty"`
}

// ShapeBand colours the hull between two fractions of the part's length.
type ShapeBand struct {
	From  float64 `json:"from"`
	To    float64 `json:"to"`
	Color string  `json:"color"`
}

// Shape piece kinds.
const (
	PiecePlate = "plate" // a flat panel: a solar wing, a fin, a grid fin
	PieceRound = "round" // a cylinder or cone along the hull: a nozzle, a dish
	PieceStrut = "strut" // a leg or a boom, from the hull outward
)

// ShapePiece is one visible piece, repeated Count times round the hull.
// Positions along the hull are fractions of the part's drawn length, like the
// outline; distances out from the center line and a panel's chord are metres.
type ShapePiece struct {
	Kind  string  `json:"kind"`
	Count int     `json:"count,omitempty"`  // 0 reads 1
	AzDeg float64 `json:"az_deg,omitempty"` // where the first one sits; 0 is the side-a port's side
	Z0    float64 `json:"z0,omitempty"`     // a plate's middle; a round's lower end; a strut's end at the hull
	Z1    float64 `json:"z1,omitempty"`     // a round's upper end; a strut's outer end
	InM   float64 `json:"in_m,omitempty"`   // a plate's or strut's inner end
	OutM  float64 `json:"out_m,omitempty"`  // its outer end; a round's distance from the center line
	Color string  `json:"color"`

	ChordM float64 `json:"chord_m,omitempty"` // plate: its size the other way
	Across bool    `json:"across,omitempty"`  // plate: the flat side faces the nose, not the side
	Panels int     `json:"panels,omitempty"`  // solar wing: how many panels it unfolds into; 0 when not published

	R0M float64 `json:"r0_m,omitempty"` // round and strut: the radius at each end
	R1M float64 `json:"r1_m,omitempty"`

	Engine bool `json:"engine,omitempty"` // a main engine nozzle: the flame leaves it
	Deploy bool `json:"deploy,omitempty"` // out only when the part rides on nothing
	Landed bool `json:"landed,omitempty"` // out only when the part stands alone on the ground: folded on the pad
}

// ShapePlain is the shape a part names when nothing is published for it.
const ShapePlain = "plain"

// PartShapes is every shape in the catalog, by the name parts use.
var PartShapes = mustLoadShapes()

func mustLoadShapes() map[string]PartShape {
	raw, err := catalogFS.ReadFile("data/shapes.json")
	if err != nil {
		panic(fmt.Sprintf("spacecraft: shapes.json: %v", err))
	}
	var f struct {
		Shapes map[string]PartShape `json:"shapes"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		panic(fmt.Sprintf("spacecraft: shapes.json: %v", err))
	}
	return f.Shapes
}
