package main

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-437): the rule files a runner reports reach the attempt's report.
func TestAgentReportKeepsTheRuleFiles(t *testing.T) {
	t.Parallel()
	got := agentReport(protocol.AgentReport{Session: "s", RulesMore: 2, Rules: []protocol.RuleFile{
		{Source: "repository", Kind: "memory", Path: "CLAUDE.md", SHA256: "ab", Status: "too_large"}}})
	want := []workflow.RuleFile{{Source: "repository", Kind: "memory", Path: "CLAUDE.md", SHA256: "ab", Status: "too_large"}}
	if !slices.Equal(got.Rules, want) || got.RulesMore != 2 {
		t.Fatalf("report %+v", got)
	}
}

// KIN-421: a chat turn answered in a fresh session (the one to resume was gone) reaches the workflow as such.
func TestAgentReportKeepsResumeMissed(t *testing.T) {
	t.Parallel()
	if got := agentReport(protocol.AgentReport{Result: "x", ResumeMissed: true}); !got.ResumeMissed {
		t.Fatalf("report %+v", got)
	}
}
