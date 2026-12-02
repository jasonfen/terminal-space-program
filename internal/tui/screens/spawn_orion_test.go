package screens

import (
	"regexp"
	"strings"
	"testing"
)

// ADR 0060 decision 6 guard 8, through the real spawn form: `SLS + Orion`
// under Mission Stacks, `Orion` under Landers & Capsules, and the bare
// `SLS Block 1` still uncrewed under Launch Vehicles.
func TestSpawnFormOrionRows(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	s.showAll = true
	out := stripANSI(s.Render(140, 0))
	group := ""
	rows := map[string]string{}
	groupOf := map[string]string{}
	for _, ln := range strings.Split(out, "\n") {
		if r := []rune(ln); len(r) > 98 {
			ln = string(r[:98]) // the VESSEL TYPE box only
		}
		txt := strings.TrimSpace(strings.Trim(ln, "│ "))
		switch txt {
		case "Launch Vehicles", "Mission Stacks", "Landers & Capsules", "Tugs & Relays", "Satellites & Payloads":
			group = txt
			continue
		}
		for _, name := range []string{"SLS Block 1", "SLS + Orion", "Orion", "Falcon 9", "Falcon Heavy", "Falcon Heavy + Gateway", "Gateway", "Falcon Heavy + Clipper", "Europa Clipper"} {
			if strings.HasPrefix(strings.TrimLeft(txt, "▸ "), name+" ") && strings.Contains(txt, "dry ") && rows[name] == "" { // first row wins: "Falcon 9 + Dragon" shares the prefix
				rows[name] = txt
				groupOf[name] = group
			}
		}
	}
	want := map[string]struct{ group, re string }{
		"SLS + Orion": {"Mission Stacks", `^▸?\s*SLS \+ Orion\s+crewed\s.*39440kN @ Isp 259s\s+5 stages`},
		"Orion":       {"Landers & Capsules", `^▸?\s*Orion\s+crewed\s.*27kN @ Isp 316s\s+2 stages`},
		// ADR 0064 guard 7: FH sits under Launch Vehicles; the F9 dry cell carries decision 3's 4,000 kg S2.
		"Falcon Heavy": {"Launch Vehicles", `^▸?\s*Falcon Heavy\s+uncrewed\s.*22821kN @ Isp 282s\s+3 stages`},
		"Falcon 9":     {"Launch Vehicles", `^▸?\s*Falcon 9\s+uncrewed\s+dry 29\.60 t\s.*7607kN @ Isp 282s\s+2 stages`},
		// ADR 0073 guard 10: the Gateway pair; S4 guard 2: the engine cells under 1 kN print newtons.
		"Falcon Heavy + Gateway": {"Mission Stacks", `^▸?\s*Falcon Heavy \+ Gateway\s+uncrewed\s.*22821kN @ Isp 282s\s+5 stages`},
		"Gateway":                {"Tugs & Relays", `^▸?\s*Gateway\s+uncrewed\s+dry 14\.33 t\s.*2\.33N @ Isp 2670s\s+2 stages`},
		// ADR 0073 guard S2.5: the Clipper pair under Satellites & Payloads.
		"Falcon Heavy + Clipper": {"Satellites & Payloads", `^▸?\s*Falcon Heavy \+ Clipper\s+uncrewed\s+dry 83\.85 t\s.*22821kN @ Isp 282s\s+4 stages`},
		"Europa Clipper":         {"Satellites & Payloads", `^▸?\s*Europa Clipper\s+uncrewed\s+dry 3\.050 t\s.*220N @ Isp 297s`},
		"SLS Block 1":            {"Launch Vehicles", `^▸?\s*SLS Block 1\s+uncrewed\s.*39440kN @ Isp 259s\s+3 stages`},
	}
	for name, w := range want {
		row, ok := rows[name]
		if !ok {
			t.Errorf("spawn form has no row %q:\n%s", name, out)
			continue
		}
		if groupOf[name] != w.group {
			t.Errorf("%q is under %q, want %q", name, groupOf[name], w.group)
		}
		if !regexp.MustCompile(w.re).MatchString(row) {
			t.Errorf("%q row = %q, want match %s", name, row, w.re)
		}
	}
}
