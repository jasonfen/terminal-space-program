// Schema v25 -> v26 (ADR 0074): the Gateway's HALO gained axial 2, radial 1 and
// radial 2, but a stage's ports are read from the save, not the catalog (since
// v15), so a Gateway already flying kept HALO's one port. Jason chose to give
// the stations already in saves the four ports (review 2026-12-06 L2 F7), so
// every stage of the Gateway loadout is backfilled from the catalog. Schema 26 is
// not released, so this rides the existing bump rather than adding a 27.
// Only Gateway stages: any other stage keeps the ports it was saved with.

package save

import "github.com/jasonfen/terminal-space-program/internal/spacecraft"

func migrateV25PayloadToV26(p *Payload) {
	crafts := make([]*Craft, 0, len(p.Crafts)+1)
	for i := range p.Crafts {
		crafts = append(crafts, &p.Crafts[i])
	}
	if p.Craft != nil {
		crafts = append(crafts, p.Craft)
	}
	for _, c := range crafts {
		MigrateWireCraftV25ToV26(c)
	}
}

// MigrateWireCraftV25ToV26 backfills the Gateway's catalog ports on one wire
// craft written before v26 (the save envelope runs it for every craft it loads).
func MigrateWireCraftV25ToV26(c *Craft) {
	if c == nil {
		return
	}
	backfillGatewayPorts(c.Stages)
	for j := range c.DockedComponents {
		backfillGatewayPorts(c.DockedComponents[j].Stages)
	}
}

func backfillGatewayPorts(stages []Stage) {
	for i := range stages {
		if stages[i].LoadoutID == "Gateway" {
			stages[i].Ports = portsToWire(spacecraft.LookupCatalogPorts(stages[i].LoadoutID, stages[i].Name))
		}
	}
}
