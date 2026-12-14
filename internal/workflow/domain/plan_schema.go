package domain

import (
	"bytes"
	_ "embed"
	"encoding/json"
)

// PlanSchemaVersion is the version of the plan JSON Schema the planner is asked to follow (KIN-34). The schema is
// versioned in the repository next to the Plan type; a test keeps both in step.
const PlanSchemaVersion = "v1"

//go:embed plan.schema.json
var planSchema []byte

// PlanSchema returns the plan JSON Schema, compacted (it is part of every planner prompt).
func PlanSchema() []byte {
	var b bytes.Buffer
	if err := json.Compact(&b, planSchema); err != nil {
		return planSchema // embedded at build time; a test parses it
	}
	return b.Bytes()
}

// planSchemaFor is the schema a prompt shows: a project with one repository is not asked for reasons per repository
// (KIN-325), and one whose agents may not read its other repositories is not asked which a step reads (KIN-329), so their
// prompts read as before. "repositories" is the last property of the plan and "reads" stands before "role"; a test keeps
// them there.
func planSchemaFor(repos []RepositoryInfo, reads bool) []byte {
	full := PlanSchema()
	if from, to := bytes.Index(full, []byte(`"reads":{`)), bytes.Index(full, []byte(`"role":{`)); (!reads || len(repos) < 2) && from >= 0 && to > from {
		full = append(bytes.Clone(full[:from]), full[to:]...)
	}
	if len(repos) > 1 {
		return full
	}
	from, to := bytes.Index(full, []byte(`,"repositories":{`)), bytes.Index(full, []byte(`},"$defs"`))
	if from < 0 || to < from {
		return full
	}
	return append(bytes.Clone(full[:from]), full[to:]...)
}
