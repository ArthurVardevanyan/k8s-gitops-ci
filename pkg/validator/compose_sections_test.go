package validator

import (
	"errors"
	"strings"
	"testing"

	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/lint/kubeconform"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/validator/check"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/validator/exempt"
)

func TestComposePRChecksSection(t *testing.T) {
	t.Parallel()
	s := ComposePRChecksSection(errors.New("title"), nil, nil, "")
	if s.Status != StatusError {
		t.Errorf("expected error section")
	}
}

// TestComposePRChecksSection_EachCheckIsItsOwnSubDropdown guards that PR
// Title/Signed Commits/PR Checklist each render as their own independent
// collapsible sub-dropdown (via composeParentFromChildren, matching
// ComposeLintingSection/ComposeStaticChecksSection's convention) rather
// than a single flat bullet list, so a reader can tell exactly which
// check(s) failed at a glance and expand only the failing one(s).
func TestComposePRChecksSection_EachCheckIsItsOwnSubDropdown(t *testing.T) {
	t.Parallel()
	s := ComposePRChecksSection(errors.New("bad title"), nil, errors.New("missing checklist item"), "")
	if strings.Count(s.Body, "<details>") != 3 {
		t.Errorf("expected 3 sub-dropdowns (one per PR check), got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "PR Title") || !strings.Contains(s.Body, "bad title") {
		t.Errorf("expected the PR Title sub-dropdown with its error, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "Signed Commits") {
		t.Errorf("expected a Signed Commits sub-dropdown even when it passed, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "PR Checklist") || !strings.Contains(s.Body, "missing checklist item") {
		t.Errorf("expected the PR Checklist sub-dropdown with its error, got:\n%s", s.Body)
	}
}

func TestComposePRChecksSection_AllPassed(t *testing.T) {
	t.Parallel()
	s := ComposePRChecksSection(nil, nil, nil, "")
	if s.Status == StatusError {
		t.Errorf("expected no error when all three checks pass")
	}
	if strings.Count(s.Body, "Passed.") != 3 {
		t.Errorf("expected all 3 checks to report Passed., got:\n%s", s.Body)
	}
}

// TestComposePRChecksSection_TitleSuggestionIsNonBlocking guards that a
// non-empty titleSuggestion (see github.PRTitleSuggestion) surfaces as a
// warning note on an otherwise-passing "PR Title" child, without ever
// tripping the section's blocking Error flag - an org's optional title
// convention must never fail the pipeline the way titleErr does.
func TestComposePRChecksSection_TitleSuggestionIsNonBlocking(t *testing.T) {
	t.Parallel()
	s := ComposePRChecksSection(nil, nil, nil, "consider referencing a ticket, e.g. JIRA-123")
	if s.Status == StatusError {
		t.Errorf("expected a title suggestion to never be blocking")
	}
	if !strings.Contains(s.Body, "PR Title") || !strings.Contains(s.Body, "consider referencing a ticket") {
		t.Errorf("expected the PR Title sub-dropdown to carry the suggestion, got:\n%s", s.Body)
	}
}

// TestComposePRChecksSection_TitleErrSuppressesSuggestion guards that a
// blocking titleErr is never diluted by also showing titleSuggestion -
// callers (github.PRTitleSuggestion) already withhold a suggestion once
// the required check fails, but the render layer must not surface a
// stale/mistakenly-passed suggestion string alongside a hard failure either.
func TestComposePRChecksSection_TitleErrSuppressesSuggestion(t *testing.T) {
	t.Parallel()
	s := ComposePRChecksSection(errors.New("bad title"), nil, nil, "consider referencing a ticket")
	if s.Status != StatusError {
		t.Errorf("expected the section to report an error")
	}
	if strings.Contains(s.Body, "consider referencing a ticket") {
		t.Errorf("expected a blocking title error to suppress the suggestion, got:\n%s", s.Body)
	}
}

// TestComposePRChecksSectionFromResult_AllPassed guards the PRValidationResult
// struct-based path (validator.Options.PRValidation) renders the same
// all-passed shape as the error-based ComposePRChecksSection.
func TestComposePRChecksSectionFromResult_AllPassed(t *testing.T) {
	t.Parallel()
	s := composePRChecksSectionFromResult(&PRValidationResult{
		TitlePassed:     true,
		CommitsPassed:   true,
		ChecklistPassed: true,
	})
	if s.Status != StatusPassed {
		t.Errorf("expected StatusPassed, got %v:\n%s", s.Status, s.Body)
	}
	if strings.Count(s.Body, "Passed.") != 3 {
		t.Errorf("expected all 3 checks to report Passed., got:\n%s", s.Body)
	}
}

// TestComposePRChecksSectionFromResult_TitleBlockingVsWarning guards that a
// failed title check only escalates to StatusError when TitleBlocking is
// set - otherwise it's a non-blocking StatusWarning (matching the
// error-based path's non-blocking title-suggestion behavior).
func TestComposePRChecksSectionFromResult_TitleBlockingVsWarning(t *testing.T) {
	t.Parallel()
	warn := composePRChecksSectionFromResult(&PRValidationResult{
		TitlePassed:     false,
		TitleMsg:        "missing conventional prefix",
		CommitsPassed:   true,
		ChecklistPassed: true,
	})
	if warn.Status != StatusWarning {
		t.Errorf("expected StatusWarning for a non-blocking title failure, got %v", warn.Status)
	}
	if !strings.Contains(warn.Body, "missing conventional prefix") {
		t.Errorf("expected the title message in the body, got:\n%s", warn.Body)
	}

	blocking := composePRChecksSectionFromResult(&PRValidationResult{
		TitlePassed:     false,
		TitleBlocking:   true,
		TitleMsg:        "missing conventional prefix",
		CommitsPassed:   true,
		ChecklistPassed: true,
	})
	if blocking.Status != StatusError {
		t.Errorf("expected StatusError for a blocking title failure, got %v", blocking.Status)
	}
}

// TestComposePRChecksSectionFromResult_UnsignedCommits guards the Signed
// Commits child renders the unsigned/total count and always errors (never
// just a warning) when CommitsPassed is false.
func TestComposePRChecksSectionFromResult_UnsignedCommits(t *testing.T) {
	t.Parallel()
	s := composePRChecksSectionFromResult(&PRValidationResult{
		TitlePassed:     true,
		ChecklistPassed: true,
		CommitsPassed:   false,
		UnsignedCount:   2,
		TotalCommits:    5,
	})
	if s.Status != StatusError {
		t.Errorf("expected StatusError for unsigned commits, got %v", s.Status)
	}
	if !strings.Contains(s.Body, "2 of 5 commit(s) unsigned.") {
		t.Errorf("expected the unsigned commit count in the body, got:\n%s", s.Body)
	}
}

// TestComposePRChecksSectionFromResult_ChecklistIncomplete guards the PR
// Checklist child renders as a blocking StatusError with the checklist
// message, matching the error-based path's treatment of checklist failures
// (a missing Change Type / required checkbox fails the pipeline).
func TestComposePRChecksSectionFromResult_ChecklistIncomplete(t *testing.T) {
	t.Parallel()
	s := composePRChecksSectionFromResult(&PRValidationResult{
		TitlePassed:     true,
		CommitsPassed:   true,
		ChecklistPassed: false,
		ChecklistMsg:    "missing required checkbox",
	})
	if s.Status != StatusError {
		t.Errorf("expected StatusError for an incomplete checklist, got %v", s.Status)
	}
	if !strings.Contains(s.Body, "missing required checkbox") {
		t.Errorf("expected the checklist message in the body, got:\n%s", s.Body)
	}
}

// TestComposePRChecksSectionFromResult_DefaultMessages guards that empty
// TitleMsg/ChecklistMsg fields fall back to a generic message rather than
// rendering an empty body.
func TestComposePRChecksSectionFromResult_DefaultMessages(t *testing.T) {
	t.Parallel()
	s := composePRChecksSectionFromResult(&PRValidationResult{
		TitlePassed:     false,
		ChecklistPassed: false,
		CommitsPassed:   true,
	})
	if !strings.Contains(s.Body, "PR title check failed.") {
		t.Errorf("expected the default title message, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "PR checklist incomplete.") {
		t.Errorf("expected the default checklist message, got:\n%s", s.Body)
	}
}

func TestComposeLintingSection(t *testing.T) {
	t.Parallel()
	outcomes := []CheckOutcome{{Name: "golangci", Status: StatusError}}
	s := ComposeLintingSection(outcomes, map[string]string{"golangci": "issues"}, "")
	if s.Status != StatusError {
		t.Errorf("expected error section")
	}
	if !strings.Contains(s.Body, "issues") {
		t.Errorf("expected failure report body in section, got:\n%s", s.Body)
	}
}

func TestComposeLintingSection_AllPassedStillShowsFullBreakdown(t *testing.T) {
	t.Parallel()
	outcomes := []CheckOutcome{
		{Name: "markdownlint", Status: StatusPassed, Skipped: true, Note: "No markdown files changed."},
		{Name: "prettier", Status: StatusPassed},
		{Name: "shellcheck", Status: StatusPassed},
		{Name: "golangci", Status: StatusPassed},
	}
	s := ComposeLintingSection(outcomes, map[string]string{}, "", ComposeKubeconformSection(KubeconformSectionOptions{Raw: &kubeconform.Result{Valid: 4}, Rendered: &kubeconform.Result{Valid: 290}, PassDepth: 2}))
	if s.Status == StatusError {
		t.Errorf("expected no error section")
	}
	for _, name := range []string{"Markdownlint", "Prettier", "Shellcheck", "golangci-lint", "Kubeconform", "Raw files", "Rendered overlays"} {
		if !strings.Contains(s.Body, name) {
			t.Errorf("expected every linter and the Kubeconform child (with its per-pass sub-dropdowns) to always render, missing %q in:\n%s", name, s.Body)
		}
	}
	if !strings.Contains(s.Body, "No markdown files changed.") {
		t.Errorf("expected the skipped markdownlint note to render, got:\n%s", s.Body)
	}
}

// TestComposeLintingSection_KubeconformChildRollsUp guards that a failing
// Kubeconform child (either schema pass) rolls the whole Linting section up
// to ❌ - the failure stays attributable to one pass via the depth-2
// sub-dropdown, but the top-level verdict never hides it.
func TestComposeLintingSection_KubeconformChildRollsUp(t *testing.T) {
	t.Parallel()
	outcomes := []CheckOutcome{
		{Name: "markdownlint", Status: StatusPassed},
		{Name: "prettier", Status: StatusPassed},
		{Name: "shellcheck", Status: StatusPassed},
		{Name: "golangci", Status: StatusPassed},
	}
	s := ComposeLintingSection(outcomes, map[string]string{}, "",
		ComposeKubeconformSection(KubeconformSectionOptions{Rendered: &kubeconform.Result{Valid: 2, Invalid: 1, Details: []kubeconform.FileResult{{Filename: "widget.yaml", Status: "invalid", Errors: []string{"boom"}}}}, PassDepth: 2}))
	if s.Status != StatusError {
		t.Errorf("expected the failing Kubeconform child to roll Linting up to %v, got %v", StatusError, s.Status)
	}
	if !strings.Contains(s.Body, "widget.yaml") {
		t.Errorf("expected the failing pass' details in the Linting body, got:\n%s", s.Body)
	}
}

func TestComposeLintingSection_MissingOutcomeRendersAsNotRun(t *testing.T) {
	t.Parallel()
	// No outcomes recorded at all (e.g. lint phase didn't run) - every check
	// must still render, as a non-failing "Not run." child, rather than
	// silently vanishing from the report.
	s := ComposeLintingSection(nil, map[string]string{}, "")
	if s.Status == StatusError {
		t.Errorf("expected no error section")
	}
	if !strings.Contains(s.Body, "Not run.") {
		t.Errorf("expected a 'Not run.' child for every check with no recorded outcome, got:\n%s", s.Body)
	}
}

func TestComposeStaticChecksSection(t *testing.T) {
	t.Parallel()
	s := ComposeStaticChecksSection(nil, map[string]string{}, "")
	if s.Status == StatusError {
		t.Errorf("expected no error section")
	}
}

// TestComposeKubeconformSection covers the combined raw+rendered Kubeconform
// child of Linting: two per-pass sub-dropdowns at the caller-supplied depth
// (so it nests as Linting → Kubeconform → pass), parent status inheriting
// the worst pass, the caller-supplied rendered "not run" reason, the
// tool-level raw-failure result, and the disabled case staying visible (as a
// flat child summary) instead of vanishing.
func TestComposeKubeconformSection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name             string
		raw              *kubeconform.Result
		rendered         *kubeconform.Result
		disabled         bool
		renderedNotRun   string
		passDepth        int // 0 means the default of 2 applied in the loop
		wantStatus       SectionStatus
		wantBodyContains []string
		wantBodyLacks    []string
	}{
		{
			name:             "both passes nil renders Not run children",
			wantStatus:       StatusPassed,
			wantBodyContains: []string{"Raw files", "Rendered overlays", "Not run."},
		},
		{
			name:           "lint-only run gets the caller-supplied rendered reason",
			renderedNotRun: "Not run (--lint-only: no Build YAML phase, nothing rendered to validate).",
			wantStatus:     StatusPassed,
			wantBodyContains: []string{
				"Not run (--lint-only: no Build YAML phase, nothing rendered to validate).",
			},
			// The generic reason must not leak when the caller says otherwise.
			wantBodyLacks: []string{"no rendered overlays to validate"},
		},
		{
			name:             "caller-supplied depth wins (passDepth 1 = first-level indent only)",
			raw:              &kubeconform.Result{Valid: 1},
			passDepth:        1,
			wantStatus:       StatusPassed,
			wantBodyContains: []string{"Raw files"},
			wantBodyLacks:    []string{summaryIndent(2)},
		},
		{
			name:             "raw tool-level failure renders an errored child, not 'Not run.'",
			raw:              kubeconformRawFailureResult(errors.New("validator: schema dir unreadable")),
			wantStatus:       StatusError,
			wantBodyContains: []string{"Raw files", "schema dir unreadable"},
			wantBodyLacks:    []string{"Not run."},
		},
		{
			name:             "rendered failure gates parent and names the pass",
			rendered:         &kubeconform.Result{Valid: 242, Invalid: 1, Details: []kubeconform.FileResult{{Filename: "widget.yaml", Status: "invalid", Errors: []string{"spec.futureField: additional property not allowed"}}}},
			wantStatus:       StatusError,
			wantBodyContains: []string{"Rendered overlays", "widget.yaml"},
		},
		{
			name:             "raw failure gates parent and names the pass",
			raw:              &kubeconform.Result{Valid: 0, Invalid: 2},
			rendered:         &kubeconform.Result{Valid: 5},
			wantStatus:       StatusError,
			wantBodyContains: []string{"Raw files"},
		},
		{
			name:             "skipped non-manifests roll up to info, never error",
			raw:              &kubeconform.Result{Valid: 3, SkippedNonManifest: []string{"inventory.yml"}},
			rendered:         &kubeconform.Result{Valid: 5},
			wantStatus:       StatusInfo,
			wantBodyContains: []string{"inventory.yml"},
		},
		{
			name:             "clean passes render summaries only",
			raw:              &kubeconform.Result{Valid: 3},
			rendered:         &kubeconform.Result{Valid: 242},
			wantStatus:       StatusPassed,
			wantBodyContains: []string{"Raw files", "Rendered overlays"},
		},
		{
			name:             "disabled stays visible with a Disabled note",
			disabled:         true,
			wantStatus:       StatusPassed,
			wantBodyContains: []string{"Disabled (--disable-checks kubeconform)."},
			wantBodyLacks:    []string{"Not run."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			passDepth := tt.passDepth
			if passDepth == 0 {
				passDepth = 2
			}
			s := ComposeKubeconformSection(KubeconformSectionOptions{Raw: tt.raw, Rendered: tt.rendered, Disabled: tt.disabled, RenderedNotRun: tt.renderedNotRun, PassDepth: passDepth})
			if s.Name != SectionKubeconform {
				t.Errorf("expected section name %q, got %q", SectionKubeconform, s.Name)
			}
			if s.Status != tt.wantStatus {
				t.Errorf("expected status %v, got %v (body:\n%s)", tt.wantStatus, s.Status, s.Body)
			}
			// What renderSubDropdown would show under Linting: the Body when
			// present, else the flat Summary (the disabled child).
			content := s.Body
			if content == "" {
				content = s.Summary
			}
			for _, want := range tt.wantBodyContains {
				if !strings.Contains(content, want) {
					t.Errorf("expected content to contain %q, got:\n%s", want, content)
				}
			}
			for _, lacks := range tt.wantBodyLacks {
				if strings.Contains(content, lacks) {
					t.Errorf("expected content NOT to contain %q, got:\n%s", lacks, content)
				}
			}
			if tt.disabled {
				if s.Body != "" {
					t.Errorf("expected the disabled child to be flat (Summary only, no Body), got:\n%s", s.Body)
				}
				return
			}
			// The pass children must render at exactly the caller-supplied
			// depth, so that once renderSubDropdown embeds this child at
			// depth 1 inside Linting (PassDepth 2), the nesting mirrors
			// Linting → Kubeconform → pass - and a caller asking for a
			// shallower depth doesn't get the old baked-in depth 2.
			if !strings.Contains(s.Body, summaryIndent(passDepth)) {
				t.Errorf("expected pass children to render at depth %d (%q prefix), got:\n%s", passDepth, summaryIndent(passDepth), s.Body)
			}
			if passDepth < 2 && strings.Contains(s.Body, summaryIndent(passDepth+1)) {
				t.Errorf("expected no indent deeper than the requested depth %d in:\n%s", passDepth, s.Body)
			}
		})
	}
}

func TestComposeStaticChecksSection_FailureIncludesFixHint(t *testing.T) {
	t.Parallel()
	outcomes := []CheckOutcome{{Name: "config-sort", Status: StatusError}}
	s := ComposeStaticChecksSection(outcomes, map[string]string{"config-sort": "some.yaml is unsorted"}, "")
	if s.Status != StatusError {
		t.Errorf("expected error section")
	}
	if !strings.Contains(s.Body, "k8s-gitops-ci sort-configs") {
		t.Errorf("expected the config-sort fix hint in the section body, got:\n%s", s.Body)
	}
}

// TestComposeStaticChecksSection_ScaffoldTableFailureIncludesFixHint guards
// that the "scaffold table" static check - wired in phases.go to
// scaffold.CheckReadmeStatus, named to match hintByCheck's "scaffold table"
// key - automatically gets its update-scaffold-status fix-command hint the
// same way every other named static check does, with no bespoke rendering
// needed.
func TestComposeStaticChecksSection_ScaffoldTableFailureIncludesFixHint(t *testing.T) {
	t.Parallel()
	outcomes := []CheckOutcome{{Name: "scaffold table", Status: StatusError}}
	s := ComposeStaticChecksSection(outcomes, map[string]string{"scaffold table": "stale entries no longer on disk: myapp/removed"}, "")
	if s.Status != StatusError {
		t.Errorf("expected error section")
	}
	if !strings.Contains(s.Body, "Scaffold Table") {
		t.Errorf("expected the Scaffold Table display name, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "k8s-gitops-ci update-scaffold-status") {
		t.Errorf("expected the scaffold table fix hint in the section body, got:\n%s", s.Body)
	}
}

// TestComposeStaticChecksSection_ScaffoldTableDisabledByDefault guards that
// the "scaffold table" check, when phases.go's default-off gating leaves it
// unenabled, renders as "Disabled." (matching golangci's same convention)
// rather than the generic "Not run." a check phases.go never even attempted
// to record an outcome for would get.
func TestComposeStaticChecksSection_ScaffoldTableDisabledByDefault(t *testing.T) {
	t.Parallel()
	outcomes := []CheckOutcome{{Name: "scaffold table", Status: StatusPassed, Skipped: true, Note: "Disabled."}}
	s := ComposeStaticChecksSection(outcomes, map[string]string{}, "")
	if s.Status == StatusError {
		t.Errorf("expected no error section")
	}
	if !strings.Contains(s.Body, "Disabled.") {
		t.Errorf("expected the Disabled. note, got:\n%s", s.Body)
	}
}

func TestComposeResourceComplianceSection(t *testing.T) {
	t.Parallel()
	s := ComposeResourceComplianceSection([]check.Finding{{CheckID: "x", Message: "m"}}, nil, nil, nil)
	if s.Status != StatusError {
		t.Errorf("expected error section")
	}
}

func TestComposeResourceComplianceSection_NoFindingsOrExemptions(t *testing.T) {
	t.Parallel()
	s := ComposeResourceComplianceSection(nil, nil, nil, nil)
	if s.Status == StatusError {
		t.Errorf("expected no error section")
	}
	if !strings.Contains(s.Body, "No compliance findings.") {
		t.Errorf("expected the no-findings message, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_MixedBlockingAndWarningRollsUpToError
// guards the worst-case rollup: when a section has BOTH blocking and pre-existing
// warning findings, the section status must be StatusError (❌ header), not
// StatusWarning - and the pre-existing warning rows must still render. This is
// the exact HomeLab#611 shape and locks in that the header propagates the worst
// child upward.
func TestComposeResourceComplianceSection_MixedBlockingAndWarningRollsUpToError(t *testing.T) {
	t.Parallel()
	blocking := []check.Finding{
		{CheckID: "image-checksum", Kind: "Deployment", Name: "touched", Value: "reg/touched:not_latest", File: "kubernetes/app/overlays/okd"},
	}
	warning := []check.Finding{
		{CheckID: "image-checksum", Kind: "Deployment", Name: "untouched", Value: "reg/untouched:not_latest", File: "kubernetes/other/overlays/okd"},
	}
	sources := map[string][]string{"Deployment/touched": {"kubernetes/app/base/deployment.yaml"}}

	s := ComposeResourceComplianceSection(blocking, warning, nil, sources)

	if s.Status != StatusError {
		t.Errorf("expected StatusError (❌) header when any finding is blocking, got %v", s.Status)
	}
	if s.Status.Icon() != "❌" {
		t.Errorf("expected the ❌ icon to propagate, got %q", s.Status.Icon())
	}
	if !strings.Contains(s.Body, "❌ Image Digest Pinning") {
		t.Errorf("expected the sub-section to be marked blocking (❌), got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "touched") || !strings.Contains(s.Body, "untouched") {
		t.Errorf("expected both blocking and pre-existing rows to render, got:\n%s", s.Body)
	}
}

func TestComposeResourceComplianceSection_WarningOnlyIsNonBlocking(t *testing.T) {
	t.Parallel()
	s := ComposeResourceComplianceSection(nil, []check.Finding{{CheckID: "image-checksum", File: "a.yaml", Message: "unpinned"}}, nil, nil)
	if s.Status != StatusWarning {
		t.Errorf("expected StatusWarning (non-blocking) for pre-existing (indirect) findings only, got %v", s.Status)
	}
	if !strings.Contains(s.Body, "⚠️") {
		t.Errorf("expected the warning icon for a non-blocking check, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_SingleOverlayShowsBuiltFile guards that a
// non-blocking finding seen in exactly one overlay renders the built-file label
// (app/<cluster>.yaml) in the Overlays column, not a bare directory or a count.
func TestComposeResourceComplianceSection_SingleOverlayShowsBuiltFile(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{
		{CheckID: "podspec-defaults", Kind: "Job", Name: "j", File: "app/overlays/pd1010", Message: "schedulerName"},
	}
	s := ComposeResourceComplianceSection(nil, findings, nil, nil)
	if !strings.Contains(s.Body, "`app/pd1010.yaml`") {
		t.Errorf("expected the single-overlay built-file label in the Overlays column, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "| Overlays |") {
		t.Errorf("expected an Overlays column header, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_BlockingShowsSourceFile guards that a
// blocking sub-section gains a "Source File(s)" column populated from the
// changed-resource sources map (the file this PR changed that defines the
// resource), while non-blocking sub-sections omit it.
func TestComposeResourceComplianceSection_BlockingShowsSourceFile(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{
		{CheckID: "podspec-defaults", Kind: "Job", Name: "j", File: "app/overlays/pd1010", Message: "schedulerName"},
	}
	sources := map[string][]string{"Job/j": {"app/base/job.yaml"}}
	s := ComposeResourceComplianceSection(findings, nil, nil, sources)
	if !strings.Contains(s.Body, "Source File(s)") {
		t.Errorf("expected a Source File(s) column for a blocking sub-section, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "`app/base/job.yaml`") {
		t.Errorf("expected the changed source file in the Source File(s) column, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_OrdersByComplianceCheckOrder guards that
// sub-sections render in the fixed complianceCheckOrder (image-checksum before
// podspec-defaults), not alphabetically.
func TestComposeResourceComplianceSection_OrdersByComplianceCheckOrder(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{
		{CheckID: "podspec-defaults", Kind: "Job", Name: "j", File: "app/overlays/pd1010", Message: "schedulerName"},
		{CheckID: "image-checksum", Kind: "Deployment", Name: "d", Value: "nginx:latest", File: "app/overlays/pd1010"},
	}
	s := ComposeResourceComplianceSection(nil, findings, nil, nil)
	img := strings.Index(s.Body, "Image Digest Pinning")
	pod := strings.Index(s.Body, "PodSpec Defaults")
	if img < 0 || pod < 0 || img > pod {
		t.Errorf("expected Image Digest Pinning before PodSpec Defaults, got img=%d pod=%d in:\n%s", img, pod, s.Body)
	}
}

func TestComposeResourceComplianceSection_GroupsByCheckID(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{
		{CheckID: "image-checksum", File: "a.yaml", Message: "unpinned a"},
		{CheckID: "image-checksum", File: "b.yaml", Message: "unpinned b"},
		{CheckID: "rbac-wildcard", File: "c.yaml", Message: "wildcard verb"},
	}
	s := ComposeResourceComplianceSection(findings, nil, nil, nil)
	if strings.Count(s.Body, "<details>") != 2 {
		t.Errorf("expected exactly 2 per-check dropdowns (one per distinct CheckID), got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "(2 finding(s))") {
		t.Errorf("expected the image-checksum group to report 2 findings, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_UsesRegisteredTableSpec guards that a
// registered check id (register_tables.go) renders its own richer columns
// and descriptive Preamble via RenderColumnedTable, instead of the generic
// flat File/Message table.
func TestComposeResourceComplianceSection_UsesRegisteredTableSpec(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{
		{CheckID: "namespace", Kind: "Pod", Name: "my-pod", File: "a.yaml", Message: "missing namespace"},
	}
	s := ComposeResourceComplianceSection(findings, nil, nil, nil)
	if !strings.Contains(s.Body, "my-pod") {
		t.Errorf("expected the Name column to render, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "Resources that are missing a `namespace` field") {
		t.Errorf("expected the namespace TableSpec's descriptive Preamble to render, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "Namespace Scope") {
		t.Errorf("expected the namespace TableSpec's descriptive Title, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_UnregisteredCheckFallsBack guards
// that a check id with no TableSpec entry (e.g. brand new, not yet given
// one) still renders something useful via the generic File/Message
// fallback, rather than being silently dropped.
func TestComposeResourceComplianceSection_UnregisteredCheckFallsBack(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{{CheckID: "brand-new-check", File: "a.yaml", Message: "some issue"}}
	s := ComposeResourceComplianceSection(findings, nil, nil, nil)
	if !strings.Contains(s.Body, "| File | Message |") {
		t.Errorf("expected the generic fallback table, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "a.yaml") || !strings.Contains(s.Body, "some issue") {
		t.Errorf("expected the finding to still render, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_DedupsFanOutAcrossFiles guards the
// dedup + Overlays-count rendering: the same underlying finding fanned out
// across multiple overlays (identical Kind/Name/Message, different File - see
// engine.go's per-unique-document fan-out) renders as ONE table row, the header
// count reports the DEDUPED unique-issue count (not the raw per-overlay
// fan-out), and the spread across overlays is shown as a count in the Overlays
// column rather than a giant path list.
func TestComposeResourceComplianceSection_DedupsFanOutAcrossFiles(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{
		{CheckID: "namespace", Kind: "Pod", Name: "my-pod", File: "app/overlays/dev", Message: "missing namespace"},
		{CheckID: "namespace", Kind: "Pod", Name: "my-pod", File: "app/overlays/prod", Message: "missing namespace"},
	}
	s := ComposeResourceComplianceSection(nil, findings, nil, nil)
	if !strings.Contains(s.Body, "(1 finding(s))") {
		t.Errorf("expected the deduped count of 1 in the header, got:\n%s", s.Body)
	}
	if got := strings.Count(s.Body, "my-pod"); got != 1 {
		t.Errorf("expected exactly 1 deduped row for the same resource/issue, got %d occurrences in:\n%s", got, s.Body)
	}
	// Overlays column shows the count of distinct overlays (2), not a file list.
	if !strings.Contains(s.Body, "| 2 |") {
		t.Errorf("expected the Overlays column to show a count of 2, got:\n%s", s.Body)
	}
	if strings.Contains(s.Body, "`app/overlays/dev`, `app/overlays/prod`") {
		t.Errorf("expected an Overlays count, not a giant path list, got:\n%s", s.Body)
	}
}

// TestComposeResourceComplianceSection_DoesNotOverDedup guards that findings
// for genuinely distinct resources are NOT collapsed together - only true
// fan-out duplicates (same resource/issue across overlays) are deduped.
func TestComposeResourceComplianceSection_DoesNotOverDedup(t *testing.T) {
	t.Parallel()
	findings := []check.Finding{
		{CheckID: "image-checksum", Kind: "Deployment", Name: "app-a", Value: "nginx:latest", File: "app/overlays/dev", Message: "unpinned"},
		{CheckID: "image-checksum", Kind: "Deployment", Name: "app-b", Value: "redis:latest", File: "app/overlays/dev", Message: "unpinned"},
	}
	s := ComposeResourceComplianceSection(nil, findings, nil, nil)
	// Distinct resources must remain separate rows.
	if !strings.Contains(s.Body, "app-a") || !strings.Contains(s.Body, "app-b") {
		t.Errorf("expected both distinct resources to render as separate rows, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "(2 finding(s))") {
		t.Errorf("expected 2 deduped rows (distinct resources), got:\n%s", s.Body)
	}
}

func TestComposeResourceComplianceSection_RendersAcceptedExemptions(t *testing.T) {
	t.Parallel()
	exempted := []exempt.Applied{
		{CheckID: "image-checksum", Kind: "Deployment", Name: "app", Value: "nginx:latest", Direct: true},
	}
	s := ComposeResourceComplianceSection(nil, nil, exempted, nil)
	if s.Status != StatusInfo {
		t.Errorf("expected StatusInfo (an audit trail, not a warning/error) when only exemptions are present (no findings), got %v", s.Status)
	}
	if !strings.Contains(s.Body, "Accepted Exemptions") {
		t.Errorf("expected an Accepted Exemptions block, got:\n%s", s.Body)
	}
	if strings.Contains(s.Body, "(pre-existing)") {
		t.Errorf("a directly-applied exemption should not be labeled pre-existing, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "directly modified") {
		t.Errorf("expected the exemption's scope column to say 'directly modified', got:\n%s", s.Body)
	}
}

func TestComposeResourceComplianceSection_AcceptedExemptionsPreExistingLabel(t *testing.T) {
	t.Parallel()
	exempted := []exempt.Applied{
		{CheckID: "image-checksum", Kind: "Deployment", Name: "app", Value: "nginx:latest", Direct: false},
	}
	s := ComposeResourceComplianceSection(nil, nil, exempted, nil)
	if !strings.Contains(s.Body, "Accepted Exemptions (pre-existing)") {
		t.Errorf("expected the pre-existing qualifier when no exemption is direct, got:\n%s", s.Body)
	}
	if !strings.Contains(s.Body, "pre-existing") {
		t.Errorf("expected the exemption's scope column to say 'pre-existing', got:\n%s", s.Body)
	}
}

func TestComposeKyvernoSection(t *testing.T) {
	t.Parallel()
	s := ComposeKyvernoSection("")
	if s.Status == StatusError {
		t.Errorf("expected no error section")
	}
}

func TestRenderSubDropdown(t *testing.T) {
	t.Parallel()
	out := RenderSubDropdown("Title", "Body")
	if out == "" {
		t.Errorf("expected dropdown")
	}
}

func TestSummaryIndent(t *testing.T) {
	t.Parallel()
	if got := summaryIndent(0); got != "" {
		t.Errorf("summaryIndent(0) = %q, want empty (top-level sections aren't indented)", got)
	}
	if got := summaryIndent(-1); got != "" {
		t.Errorf("summaryIndent(-1) = %q, want empty", got)
	}
	one := summaryIndent(1)
	if one == "" {
		t.Fatal("summaryIndent(1) = \"\", want a non-empty indent")
	}
	two := summaryIndent(2)
	if two != one+one {
		t.Errorf("summaryIndent(2) = %q, want two repetitions of summaryIndent(1) (%q)", two, one)
	}
}

func TestRenderSubDropdown_ReportSection_Nested(t *testing.T) {
	t.Parallel()
	var sb strings.Builder
	renderSubDropdown(&sb, ReportSection{Name: "Child", Status: StatusError, Body: "details here"}, 1)
	out := sb.String()
	if !strings.Contains(out, "❌ Child") {
		t.Errorf("expected the status icon + name in the summary, got:\n%s", out)
	}
	if !strings.Contains(out, "details here") {
		t.Errorf("expected the Body to be rendered, got:\n%s", out)
	}
	if !strings.Contains(out, summaryIndent(1)) {
		t.Errorf("expected the depth-1 indent prefix, got:\n%s", out)
	}
}

func TestRenderSubDropdown_ReportSection_UsesSummaryWhenBodyEmpty(t *testing.T) {
	t.Parallel()
	var sb strings.Builder
	renderSubDropdown(&sb, ReportSection{Name: "Child", Status: StatusPassed, Summary: "Passed."}, 1)
	out := sb.String()
	if !strings.Contains(out, "✅ Child") {
		t.Errorf("expected passed icon + name, got:\n%s", out)
	}
	if !strings.Contains(out, "Passed.") {
		t.Errorf("expected the Summary to render when Body is empty, got:\n%s", out)
	}
}

func TestDisplayName(t *testing.T) {
	t.Parallel()
	if got := displayName("markdownlint"); got != "Markdownlint" {
		t.Errorf("displayName(markdownlint) = %q, want Markdownlint", got)
	}
	if got := displayName("golangci"); got != "golangci-lint" {
		t.Errorf("displayName(golangci) = %q, want golangci-lint", got)
	}
	if got := displayName("some-unknown-check"); got != "Some-unknown-check" {
		t.Errorf("displayName(some-unknown-check) = %q, want a titleCase fallback", got)
	}
}

// TestComplianceCheckOrder_IncludesAllTableSpecs guards against a
// regression where a compliance check had a registered TableSpec but was
// omitted from complianceCheckOrder. phases.go only copies checks present
// in that list into the composed section's direct/indirect classification,
// so an omitted check's findings were silently dropped from the Resource
// Compliance section (and its live "N finding(s)" log line) had no matching
// table - the placeholder/cluster-identity bug. Every check that renders a
// table must appear in the order list so the composed section and the live
// per-check log always agree.
func TestComplianceCheckOrder_IncludesAllTableSpecs(t *testing.T) {
	t.Parallel()
	inOrder := make(map[string]bool, len(complianceCheckOrder))
	for _, id := range complianceCheckOrder {
		inOrder[id] = true
	}
	// Every registered TableSpec must be present in complianceCheckOrder -
	// including image-checksum (present as exempt.IDImageChecksum), so this
	// guard also catches its removal.
	for id := range checkTableSpecs {
		if !inOrder[id] {
			t.Errorf("check %q has a registered TableSpec but is missing from complianceCheckOrder; its findings would be dropped from the composed Resource Compliance section", id)
		}
	}
}

// TestComposeResourceComplianceSection_NonBlockingPlaceholderSurfaces is the
// end-to-end regression for the placeholder visibility bug: a non-blocking
// (pre-existing, no-diff) placeholder finding must roll the section up to
// StatusWarning and include its per-finding table in the body, so it prints
// to the console instead of being reduced to a bare count.
func TestComposeResourceComplianceSection_NonBlockingPlaceholderSurfaces(t *testing.T) {
	t.Parallel()
	f := check.Finding{
		CheckID: IDPlaceholder,
		File:    "tekton/tasks/k8s-deploy/0.1.1/k8s-deploy.yaml",
		Value:   "<VERSION>",
		Message: "tekton/tasks/k8s-deploy/0.1.1/k8s-deploy.yaml:85: unresolved placeholder \"<VERSION>\"",
	}
	sec := ComposeResourceComplianceSection(nil, []check.Finding{f}, nil, nil)
	if sec.Status != StatusWarning {
		t.Fatalf("expected StatusWarning for a non-blocking placeholder finding, got %v", sec.Status)
	}
	if !strings.Contains(sec.Body, "<VERSION>") || !strings.Contains(sec.Body, "k8s-deploy.yaml") {
		t.Errorf("expected the section body to contain the per-finding table (file + placeholder), got:\n%s", sec.Body)
	}
}

func TestApplyFailedBuildSkipNote(t *testing.T) {
	passed := ReportSection{Name: "Resource Compliance", Status: StatusPassed, Body: "No compliance findings."}
	errSec := ReportSection{Name: "Resource Compliance", Status: StatusError, Body: "existing finding"}

	if got := applyFailedBuildSkipNote(passed, nil); got != passed {
		t.Errorf("nothing skipped must leave section unchanged, got %+v", got)
	}
	got := applyFailedBuildSkipNote(passed, []string{"a/components/x/c.yaml"})
	if got.Status != StatusWarning {
		t.Errorf("passed section should downgrade to warning, got %v", got.Status)
	}
	if !strings.Contains(got.Body, "failed to build") || !strings.Contains(got.Body, "`a/components/x/c.yaml`") {
		t.Errorf("note missing, body=%q", got.Body)
	}
	if !strings.Contains(got.Body, "No compliance findings.") {
		t.Errorf("expected original body preserved, got:\n%s", got.Body)
	}
	got = applyFailedBuildSkipNote(errSec, []string{"f.yaml"})
	if got.Status != StatusError || !strings.Contains(got.Body, "existing finding") || !strings.Contains(got.Body, "`f.yaml`") {
		t.Errorf("error section must stay error and keep body, got %+v", got)
	}
}
