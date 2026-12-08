package ai

import (
	"fmt"
	"strings"
	"sync"

	niloracle "github.com/joysriramsarkar/nilLang/compiler/oracle"
)

// MemberInfo describes a property or method on an Alap component
type MemberInfo struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"` // "property" | "method"
	Signature   string `json:"signature"`
	Description string `json:"description"`
}

// ComponentTruth contains the ground truth of an Alap component
type ComponentTruth struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Members     map[string]MemberInfo `json:"members"`
}

// ApplicationTruth contains complete knowledge of an Alap application
type ApplicationTruth struct {
	Components map[string]ComponentTruth `json:"components"`
	Routes     []string                  `json:"routes"`
	Entities   []string                  `json:"entities"`
	Services   []string                  `json:"services"`
	mu         sync.RWMutex
}

// NewApplicationTruth creates and initializes standard Alap truth
func NewApplicationTruth() *ApplicationTruth {
	at := &ApplicationTruth{
		Components: make(map[string]ComponentTruth),
		Routes:     []string{"/home", "/products", "/users"},
		Entities:   []string{"User", "Post", "Order"},
		Services:   []string{"UserService", "OrderService"},
	}
	at.registerStandardComponents()
	return at
}

func (at *ApplicationTruth) registerStandardComponents() {
	// Button component
	at.RegisterComponent(ComponentTruth{
		Name:        "Button",
		Description: "Interactive button widget",
		Members: map[string]MemberInfo{
			"label":    {Name: "label", Kind: "property", Signature: "String", Description: "Button display label"},
			"onClick":  {Name: "onClick", Kind: "method", Signature: "fn() -> Void", Description: "Click event callback"},
			"disabled": {Name: "disabled", Kind: "property", Signature: "Bool", Description: "Whether button is interactive"},
			"variant":  {Name: "variant", Kind: "property", Signature: "String", Description: "primary | secondary | danger"},
		},
	})

	// Input component
	at.RegisterComponent(ComponentTruth{
		Name:        "Input",
		Description: "Text input element",
		Members: map[string]MemberInfo{
			"placeholder": {Name: "placeholder", Kind: "property", Signature: "String"},
			"value":       {Name: "value", Kind: "property", Signature: "String"},
			"onChange":    {Name: "onChange", Kind: "method", Signature: "fn(String) -> Void"},
		},
	})

	// Page component
	at.RegisterComponent(ComponentTruth{
		Name:        "Page",
		Description: "Full page layout container",
		Members: map[string]MemberInfo{
			"title":      {Name: "title", Kind: "property", Signature: "String"},
			"add":        {Name: "add", Kind: "method", Signature: "fn(Component) -> Page"},
			"setNav":     {Name: "setNav", Kind: "method", Signature: "fn(Navigation) -> Page"},
			"setFooter":  {Name: "setFooter", Kind: "method", Signature: "fn(String) -> Page"},
			"renderANSI": {Name: "renderANSI", Kind: "method", Signature: "fn(Theme) -> String"},
			"renderHTML": {Name: "renderHTML", Kind: "method", Signature: "fn(Theme) -> String"},
		},
	})
	// Navigation component
	at.RegisterComponent(ComponentTruth{
		Name:        "Navigation",
		Description: "Top navigation bar",
		Members: map[string]MemberInfo{
			"brand":   {Name: "brand", Kind: "property", Signature: "String"},
			"addItem": {Name: "addItem", Kind: "method", Signature: "fn(String, String) -> Navigation"},
			"items":   {Name: "items", Kind: "property", Signature: "List"},
		},
	})

	// Dashboard component
	at.RegisterComponent(ComponentTruth{
		Name:        "Dashboard",
		Description: "Metric cards grid layout",
		Members: map[string]MemberInfo{
			"title":     {Name: "title", Kind: "property", Signature: "String"},
			"addMetric": {Name: "addMetric", Kind: "method", Signature: "fn(String, String, String) -> Dashboard"},
			"metrics":   {Name: "metrics", Kind: "property", Signature: "List"},
		},
	})

	// Table component
	at.RegisterComponent(ComponentTruth{
		Name:        "Table",
		Description: "Tabular data display",
		Members: map[string]MemberInfo{
			"headers": {Name: "headers", Kind: "property", Signature: "List"},
			"addRow":  {Name: "addRow", Kind: "method", Signature: "fn(...String) -> Table"},
			"rows":    {Name: "rows", Kind: "property", Signature: "List"},
		},
	})

	// Form component
	at.RegisterComponent(ComponentTruth{
		Name:        "Form",
		Description: "Interactive form component",
		Members: map[string]MemberInfo{
			"title":    {Name: "title", Kind: "property", Signature: "String"},
			"addField": {Name: "addField", Kind: "method", Signature: "fn(String, String, String) -> Form"},
			"fields":   {Name: "fields", Kind: "property", Signature: "List"},
		},
	})

	// Card component
	at.RegisterComponent(ComponentTruth{
		Name:        "Card",
		Description: "Surface card container",
		Members: map[string]MemberInfo{
			"title": {Name: "title", Kind: "property", Signature: "String"},
			"body":  {Name: "body", Kind: "property", Signature: "String"},
		},
	})

	// ui namespace
	at.RegisterComponent(ComponentTruth{
		Name:        "ui",
		Description: "Alap UI Namespace",
		Members: map[string]MemberInfo{
			"newPage":       {Name: "newPage", Kind: "method", Signature: "fn(String) -> Page"},
			"newNavigation": {Name: "newNavigation", Kind: "method", Signature: "fn(String) -> Navigation"},
			"newDashboard":  {Name: "newDashboard", Kind: "method", Signature: "fn(String) -> Dashboard"},
			"newTable":      {Name: "newTable", Kind: "method", Signature: "fn(...String) -> Table"},
			"newForm":       {Name: "newForm", Kind: "method", Signature: "fn(String) -> Form"},
			"newCard":       {Name: "newCard", Kind: "method", Signature: "fn(String, String) -> Card"},
		},
	})
}

func (at *ApplicationTruth) RegisterComponent(ct ComponentTruth) {
	at.mu.Lock()
	defer at.mu.Unlock()
	at.Components[ct.Name] = ct
}

// ─── HALLUCINATION GUARD ───────────────────────────────────────────────────

// ValidationResult represents the member access verification result
type ValidationResult struct {
	Valid            bool     `json:"valid"`
	ComponentName    string   `json:"component_name"`
	MemberName       string   `json:"member_name"`
	ErrorMessage     string   `json:"error_message,omitempty"`
	AvailableMembers []string `json:"available_members,omitempty"`
}

// ValidateMemberAccess checks if a member exists on an Alap component (Section 15)
func (at *ApplicationTruth) ValidateMemberAccess(componentName, memberName string) *ValidationResult {
	at.mu.RLock()
	defer at.mu.RUnlock()

	var comp ComponentTruth
	found := false
	for cName, c := range at.Components {
		if strings.EqualFold(cName, componentName) {
			comp = c
			found = true
			break
		}
	}

	if !found {
		return &ValidationResult{
			Valid:         false,
			ComponentName: componentName,
			MemberName:    memberName,
			ErrorMessage:  fmt.Sprintf("Unknown component %q", componentName),
		}
	}

	for mName := range comp.Members {
		if strings.EqualFold(mName, memberName) {
			return &ValidationResult{
				Valid:         true,
				ComponentName: componentName,
				MemberName:    memberName,
			}
		}
	}

	// Unknown member: collect available members for AI guidance
	available := make([]string, 0, len(comp.Members))
	for mName, mInfo := range comp.Members {
		if mInfo.Kind == "method" {
			available = append(available, fmt.Sprintf("%s.%s(...)", strings.ToLower(componentName), mName))
		} else {
			available = append(available, fmt.Sprintf("%s.%s", strings.ToLower(componentName), mName))
		}
	}

	return &ValidationResult{
		Valid:            false,
		ComponentName:    componentName,
		MemberName:       memberName,
		ErrorMessage:     fmt.Sprintf("Unknown member: %s.%s()", strings.ToLower(componentName), memberName),
		AvailableMembers: available,
	}
}

// ─── VERIFIED NOVELTY PIPELINE ──────────────────────────────────────────────

type ProposalStatus string

const (
	StatusExperimental ProposalStatus = "EXPERIMENTAL"
	StatusVerified     ProposalStatus = "VERIFIED"
	StatusRejected     ProposalStatus = "REJECTED"
)

type ComponentProposal struct {
	Name        string         `json:"name"`
	Author      string         `json:"author"`
	Status      ProposalStatus `json:"status"`
	SourceCode  string         `json:"source_code"`
	Tests       string         `json:"tests"`
	Permissions []string       `json:"permissions"`
}

type StageResult struct {
	StageName string `json:"stage_name"`
	Passed    bool   `json:"passed"`
	Message   string `json:"message"`
}

type VerificationReport struct {
	ProposalName string         `json:"proposal_name"`
	FinalStatus  ProposalStatus `json:"final_status"`
	Stages       []StageResult  `json:"stages"`
}

// VerifiedNoveltyPipeline validates AI-proposed components through the same
// six stages the language oracle uses.
//
// It used to report every stage after the first as passed without doing any of
// the work: "Unit Test", "Integration Test" and "UI Test" were literal `true`
// values. A proposal with an empty test suite and a source that had never been
// parsed was therefore certified as Verified Novelty. The stages now delegate to
// compiler/oracle, which parses, type-checks, lowers and *executes* the tests;
// a failure at any stage leaves the proposal Experimental (or Rejected, for a
// security refusal), never Verified.
type VerifiedNoveltyPipeline struct{}

func NewVerifiedNoveltyPipeline() *VerifiedNoveltyPipeline {
	return &VerifiedNoveltyPipeline{}
}

// Verify executes the 6-stage lifecycle
func (p *VerifiedNoveltyPipeline) Verify(prop *ComponentProposal) *VerificationReport {
	proposal := &niloracle.NoveltyProposal{
		Name:         prop.Name,
		Author:       prop.Author,
		SourceCode:   prop.SourceCode,
		Tests:        prop.Tests,
		Capabilities: prop.Permissions,
		State:        niloracle.StateExperimental,
	}

	result := niloracle.NewVerifiedNoveltyEngine(niloracle.NewCompilerOracle()).Verify(proposal)

	report := &VerificationReport{
		ProposalName: prop.Name,
		FinalStatus:  StatusExperimental,
		Stages:       make([]StageResult, 0, len(result.Stages)),
	}

	failed := false
	securityFailed := false
	for _, stage := range result.Stages {
		report.Stages = append(report.Stages, StageResult{
			StageName: stage.Name,
			Passed:    stage.Passed,
			Message:   stage.Message,
		})
		if !stage.Passed {
			failed = true
			if strings.Contains(strings.ToLower(stage.Name), "security") {
				securityFailed = true
			}
		}
	}

	switch {
	case !failed && result.FinalState == niloracle.StateVerified:
		report.FinalStatus = StatusVerified
		prop.Status = StatusVerified
	case securityFailed:
		report.FinalStatus = StatusRejected
		prop.Status = StatusRejected
	default:
		report.FinalStatus = StatusExperimental
		prop.Status = StatusExperimental
	}

	return report
}
