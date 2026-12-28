package screens

import (
	"strings"
	"testing"
)

// ADR 0055 slice 2: the DOCKING page holds 15 rows (the box's limit at 140x40,
// ADR 0053 "As built" 9) with the centerline row on it, and (TestHelpRowsWrapAndNothingIsCut shows every row).
func TestHelpDockingPageIsFifteenRowsWithCenterline(t *testing.T) {
	var page helpSection
	for _, s := range helpSections {
		if strings.HasPrefix(s.header, "DOCKING") {
			page = s
		}
	}
	if len(page.rows()) != 15 {
		t.Errorf("DOCKING page has %d rows, want 15", len(page.rows()))
	}
	found := false
	for _, r := range page.rows() {
		found = found || r[0] == "centerline"
	}
	if !found {
		t.Error("DOCKING page has no centerline row")
	}
}
