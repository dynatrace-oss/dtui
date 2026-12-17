package tui

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

type investigationField struct{ label, value string }

type investigationTable struct {
	fields []string
}

var investigationTables = map[string]investigationTable{
	"problems": {}, "traces": {},
	"services": {}, "hosts": {}, "processes": {}, "pods": {}, "containers": {},
	"workloads": {}, "namespaces": {}, "nodes": {}, "clusters": {}, "aws": {},
	"azure": {}, "entities": {}, "resources": {}, "frontends": {}, "databases": {},
	"genai":           {},
	"logs":            {fields: []string{"timestamp", "loglevel", "trace_id", "span_id"}},
	"agentlogs":       {fields: []string{"timestamp", "loglevel", "trace_id", "span_id"}},
	"patterns":        {fields: []string{"numberOfMatches"}},
	"events":          {fields: []string{"event.id", "event.kind", "event.type", "event.status", "event.start", "event.end"}},
	"bizevents":       {fields: []string{"event.id", "event.type", "event.provider", "timestamp"}},
	"sessions":        {fields: []string{"dt.rum.session.id", "start_time", "error.count", "view_summary_count", "end_reason"}},
	"userevents":      {fields: []string{"dt.rum.session.id", "trace.id", "start_time", "characteristics.classifier"}},
	"slos":            {fields: []string{"id", "name", "status", "sli", "target", "errorBudget", "window"}},
	"vulnerabilities": {fields: vulnerabilityInvestigationFields},
	"metrics":         {fields: []string{"metric.key", "series"}},
	"synthetic":       {fields: []string{"id", "entity.name", "monitor.type"}},
	"executions":      {fields: []string{"dt.synthetic.monitor.id", "event.id", "event.type", "result.state", "timestamp"}},
	"tables":          {fields: []string{"name", "type"}},
	"buckets":         {fields: []string{"name", "dt.system.table", "dt.bucket.class", "retention_days"}},
	"files":           {fields: []string{"name", "type", "lookup_field"}},
	"records":         {},
}

var vulnerabilityInvestigationFields = []string{
	"vulnerability.id", "display_id", "vulnerability.display_id", "status", "vulnerability.resolution.status",
	"level", "vulnerability.risk.level", "title", "vulnerability.title",
}

func (i *investigation) add(label, value string) {
	if value != "" {
		i.fields = append(i.fields, investigationField{label, value})
	}
}

func (i *investigation) addRecord(rec map[string]any, keys []string) {
	for _, key := range keys {
		switch val := rec[key].(type) {
		case string:
			i.add(key, val)
		case bool, int, int64, float64, json.Number:
			i.add(key, catalog.FormatValue(val))
		}
	}
}

func (v *tableView) Investigation(now time.Time) investigation {
	rec, entity := v.Selection()
	if rec == nil {
		return investigation{}
	}
	switch v.spec.Name {
	case "problems":
		return investigation{problem: rec, window: catalog.ProblemWindow(rec, now), affected: catalog.ProblemAffectedEntities(rec)}
	case "traces":
		return investigation{span: rec, traceID: catalog.Str(rec, "trace.id"), window: v.scope.Timeframe}
	}
	i := investigation{kind: v.spec.Name, entity: entity, scope: v.scope.Entity, noSegments: v.spec.API != ""}
	if v.spec.UsesScope() {
		i.window, i.pickerWindow = v.scope.Timeframe, true
	}
	i.addRecord(rec, investigationTables[v.spec.Name].fields)
	switch v.spec.Name {
	case "logs", "agentlogs", "events":
		if entity != nil {
			i.entity = &catalog.Entity{ID: entity.ID, Type: entity.Type}
		}
	case "records":
		i.window = catalog.Timeframe{}
		if v.scope.Arg != "" {
			i.add("Dataset", v.scope.Arg)
		} else if name := catalog.Str(rec, "name"); name != "" {
			i.add("Dataset", name)
		} else {
			return investigation{}
		}
	case "aws", "azure", "entities":
		typ := catalog.Str(rec, "type")
		if typ == "" {
			return investigation{}
		}
		i.add("Selected type", typ)
	case "userevents":
		i.add("Session scope", v.scope.Arg)
	case "executions":
		i.add("Monitor scope", v.scope.Arg)
	case "slos":
		i.window = catalog.Timeframe{}
		i.queryNote = "Use a read-only SLO lookup in the named dtctl context; the evaluation window is shown above if available."
	}
	i.add("Scope trace ID", v.scope.TraceID)
	for _, e := range v.scope.Entities[:min(len(v.scope.Entities), 3)] {
		i.add("Scope entity ID", e.ID)
	}
	if len(v.searches)+len(v.facets) > 0 || v.scope.Pattern != "" {
		i.queryNote = "The table's DQL is omitted because its search, facet, or pattern literals could contain sensitive data."
	}
	if i.queryNote == "" {
		i.query = v.DQL()
	}
	if v.spec.Name == "patterns" {
		i.add("Pattern context", "Match count only; the expression and example lines are not shared.")
	}
	return i
}

func (v *problemView) Investigation(time.Time) investigation {
	return investigation{problem: v.rec, window: v.window, affected: v.affected}
}

func (v *waterfallView) Investigation(time.Time) investigation {
	span, _ := v.Selection()
	return investigation{span: span, traceID: v.TraceID(), window: v.tf, query: v.DQL()}
}

func (v *queryView) Investigation(time.Time) investigation {
	dql, kind := v.current, "DQL query results"
	if v.editing {
		dql, kind = v.editor.Value(), "DQL editor draft"
	}
	if strings.TrimSpace(dql) == "" {
		return investigation{}
	}
	return investigation{
		kind: kind, verbatimDQL: dql, noSegments: v.editing,
		queryNote: "Query text is withheld. Use the original query's timeframe, if any; no dtui window is applied.",
	}
}

func (v *detailView) Investigation(now time.Time) investigation {
	if source := investigationSource(v.activeView()); source != nil {
		if i := source.Investigation(now); i.kind != "" || i.traceID != "" || i.problem != nil {
			if i.scope == nil && v.entity.ID != "" {
				i.scope = &v.entity
			}
			return i
		}
	}
	if v.entity.ID == "" {
		return investigation{}
	}
	_, entity := v.Selection()
	return investigation{kind: "entity detail", entity: entity, scope: &v.entity}
}

func (v *inspectorView) Investigation(time.Time) investigation {
	_, entity := v.Selection()
	return investigation{kind: "entity inspector", entity: entity, scope: v.entity, query: v.DQL()}
}

func (v *navView) Investigation(time.Time) investigation {
	_, entity := v.Selection()
	if entity == nil {
		return investigation{}
	}
	i := investigation{kind: "Smartscape", entity: entity}
	if v.mode == navWalk {
		i.scope, i.query = &v.root, v.DQL()
	}
	return i
}

func (v *relationsView) Investigation(time.Time) investigation {
	_, entity := v.Selection()
	return investigation{kind: "Smartscape relations", entity: entity, scope: &v.entity, query: v.DQL()}
}

func (v *metricsView) Investigation(time.Time) investigation {
	_, entity := v.Selection()
	if entity == nil && v.key == "" && v.DQL() == "" {
		return investigation{}
	}
	i := investigation{kind: "metrics chart", entity: entity, window: v.tf, query: v.DQL()}
	i.add("Metric key", v.key)
	i.add("Split dimension", v.splitDim)
	return i
}

func (v *vulnerabilityView) Investigation(time.Time) investigation {
	if v.id == "" {
		return investigation{}
	}
	i := investigation{kind: "vulnerability detail", query: catalog.VulnDetailQuery(v.id)}
	i.add("Vulnerability ID", v.id)
	i.addRecord(v.full(), vulnerabilityInvestigationFields)
	return i
}

func (v *timelineView) Investigation(time.Time) investigation {
	if v.sessionID == "" {
		return investigation{}
	}
	rec, entity := v.Selection()
	i := investigation{kind: "RUM session timeline", entity: entity, query: v.DQL()}
	i.add("Session ID", v.sessionID)
	i.addRecord(rec, []string{"trace.id", "start_time", "characteristics.classifier"})
	return i
}
