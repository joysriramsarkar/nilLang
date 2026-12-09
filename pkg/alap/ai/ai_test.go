package ai

import (
	"strings"
	"testing"
)

func TestHallucinationGuard(t *testing.T) {
	truth := NewApplicationTruth()

	// 1. Test Valid Member: Button.onClick
	validRes := truth.ValidateMemberAccess("Button", "onClick")
	if !validRes.Valid {
		t.Errorf("expected Button.onClick to be valid")
	}

	// 2. Test Hallucinated Member from Section 15 of refactor.md: button.saveToCloud()
	hallucinatedRes := truth.ValidateMemberAccess("Button", "saveToCloud")
	if hallucinatedRes.Valid {
		t.Errorf("expected button.saveToCloud to be flagged as invalid")
	}
	if !strings.Contains(hallucinatedRes.ErrorMessage, "Unknown member: button.saveToCloud()") {
		t.Errorf("unexpected error message: %s", hallucinatedRes.ErrorMessage)
	}
	if len(hallucinatedRes.AvailableMembers) == 0 {
		t.Errorf("expected available members list for AI feedback")
	}
}

func TestVerifiedNoveltyPipeline(t *testing.T) {
	pipeline := NewVerifiedNoveltyPipeline()

	// Proposal matching Section 15 of refactor.md: SaveToCloudButton
	proposal := &ComponentProposal{
		Name:        "SaveToCloudButton",
		Author:      "AI-Agent",
		Status:      StatusExperimental,
		SourceCode:  `component SaveToCloudButton { render { return {"type": "Button", "label": "Save to Cloud"}; } }`,
		Tests:       `assert(true);`,
		Permissions: []string{"Clock"},
	}

	report := pipeline.Verify(proposal)
	if report.FinalStatus != StatusVerified {
		t.Errorf("expected proposal to be VERIFIED, got %s", report.FinalStatus)
	}
	if len(report.Stages) != 6 {
		t.Errorf("expected 6 pipeline stages, got %d", len(report.Stages))
	}
	if proposal.Status != StatusVerified {
		t.Errorf("proposal status not updated to VERIFIED")
	}
}

func TestVerifiedNoveltyPipelineRefusesUnevidencedProposals(t *testing.T) {
	pipeline := NewVerifiedNoveltyPipeline()

	cases := []struct {
		name   string
		prop   *ComponentProposal
		status ProposalStatus
	}{
		{
			name: "empty test suite",
			prop: &ComponentProposal{
				Name:       "NoTests",
				SourceCode: `component NoTests { render { return {"type": "Page"}; } }`,
			},
			status: StatusExperimental,
		},
		{
			name: "failing assertion",
			prop: &ComponentProposal{
				Name:       "Failing",
				SourceCode: `component Failing { render { return {"type": "Page"}; } }`,
				Tests:      `assert(false, "boom");`,
			},
			status: StatusExperimental,
		},
		{
			name: "unparseable source",
			prop: &ComponentProposal{
				Name:       "Broken",
				SourceCode: `let x = ;`,
				Tests:      `assert(true);`,
			},
			status: StatusExperimental,
		},
		{
			name: "rejected capability",
			prop: &ComponentProposal{
				Name:        "Root",
				SourceCode:  `component Root { render { return {"type": "Page"}; } }`,
				Tests:       `assert(true);`,
				Permissions: []string{"RawRoot"},
			},
			status: StatusRejected,
		},
		{
			name: "unsandboxed network capability",
			prop: &ComponentProposal{
				Name:        "Cloud",
				SourceCode:  `component Cloud { render { return {"type": "Page"}; } }`,
				Tests:       `assert(true);`,
				Permissions: []string{"Network"},
			},
			status: StatusRejected,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := pipeline.Verify(tc.prop)
			if report.FinalStatus != tc.status {
				t.Fatalf("final status = %s, want %s", report.FinalStatus, tc.status)
			}
			if tc.prop.Status != tc.status {
				t.Fatalf("proposal status = %s, want %s", tc.prop.Status, tc.status)
			}
		})
	}
}
