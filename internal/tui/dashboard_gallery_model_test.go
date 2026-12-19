package tui

import (
	"strings"
	"testing"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardGalleryQueryOptionsAndVariables(t *testing.T) {
	doc := dashboardGalleryDoc(t)
	variable := doc.Variables[0]
	if variable.Type != "query" || variable.Key != "Service" {
		t.Fatalf("first dashboard variable = %+v", variable)
	}
	vars := map[string]catalog.DashboardVarValue{
		"Service":     {Values: []string{"payments"}},
		"Environment": {Values: []string{"staging"}, Multiple: true},
		"Dimension":   {Values: []string{"service.name"}},
		"Phrase":      {Values: []string{"timeout"}},
		"Limit":       {Values: []string{"25"}},
		"Scripted":    {Values: []string{"synthetic-default"}},
	}
	start, end := catalog.TimeframeBounds(catalog.Timeframes[0], catalog.Now())
	query := catalog.SubstituteVariables(
		doc.QueryForTile(doc.Tiles["48"]),
		catalog.WithTimeframeVars(vars, start, end),
	)
	for _, want := range []string{
		`service == "payments"`,
		`array("staging")`,
		`"""timeout"""`,
		"`service.name`",
		"| limit 25",
		start,
		end,
	} {
		if !strings.Contains(query, want) {
			t.Errorf("substituted query missing %q:\n%s", want, query)
		}
	}
}
