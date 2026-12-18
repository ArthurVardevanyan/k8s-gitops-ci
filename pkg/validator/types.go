package validator

import (
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/hook"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/lint/kubeconform"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/logger"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/overlay"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/provider"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/validator/check"
)

// DefaultAssumeOpenShift is an org-level enablement seam: when a caller
// leaves Options.AssumeOpenShift false, RunAll defaults it from this
// package var. Defaults to false (no behavior change unless set).
var DefaultAssumeOpenShift bool

// Options configures the validator orchestration.
//
// Step/check enablement uses one generic ID-based mechanism instead of
// dedicated boolean flags per step: every gateable step (per-doc/per-overlay
// checks registered in pkg/validator/check, as well as standalone steps like
// "golangci" and "kyverno") has a string ID. Steps default to enabled unless
// they're explicitly opted out via DisabledChecks, EXCEPT steps registered as
// default-off (see defaultOffSteps in phases.go, e.g. "kyverno"), which stay
// disabled until their ID is explicitly listed in EnabledChecks. See
// stepEnabled in phases.go.
type Options struct {
	RepoURL        string
	PR             string
	BaseRef        string
	Revision       string
	TriggerComment string
	// HookSource is the raw hook-source signal (e.g. "main"/"pr"/"local",
	// wired straight through from pipeline.Options.HookSource / the CLI's
	// --hook-source flag) that hook.ResolveSource normalizes - fail-closed
	// to the base/target branch's test.sh - before every app's hooks and
	// EXEMPTIONS are resolved. See resolveHookSource in hook_wiring.go.
	HookSource       hook.Source
	LintOnly         bool
	Verbose          bool
	IncludeDeletions bool
	AssumeOpenShift  bool     // treat OpenShift/OKD-only API groups as exempt from the sync-options check; see syncopts.AssumeOpenShift
	DisabledChecks   []string // IDs to disable entirely (e.g. "sync-options", "golangci", "avp"); only affects steps that default to enabled
	EnabledChecks    []string // IDs to explicitly enable; only affects steps that default to disabled (e.g. "kyverno")
	Concurrency      int
	Apps, Clusters   []string
	// Dirs is the single changeset-scoping source for path prefixes:
	// populated from either the --dirs flag or (for test) positional
	// [dirs...] args, both of which do the same full recursive walk of
	// exactly these paths, replacing diff/PR-based changeset resolution
	// entirely - see resolveChangeset and docs/CI.md's Modes section for
	// the exact semantics (and cmd/k8s-gitops-ci/main.go's
	// parseTestOptions for how positional args take precedence over the
	// flag when both are given).
	Dirs []string
	// FullScan validates every file on disk and every overlay in the
	// repository, ignoring git diff entirely. Takes priority over Dirs
	// when both are set.
	FullScan bool
	// Quiet suppresses passing sections entirely (like the former
	// test --all mode) and always exits 0, regardless of findings.
	Quiet     bool
	Providers provider.Providers
	// PostComment controls whether the validator/pipeline posts a PR
	// comment summarizing the run. Contract field threaded through to the
	// comment-posting guard.
	PostComment bool
	// RepoDir is the repository directory path (cloned repo working dir).
	RepoDir string

	// PRValidation carries results from pre-validation PR checks (title,
	// signing, checklist) so they can be included in the unified report.
	PRValidation *PRValidationResult
	// PreErrors are blocking errors from pre-validation phases (e.g. PR
	// title, checklist) that should be surfaced in the report/error summary.
	PreErrors []string
	// Timing allows an external TimingCollector to be passed in (e.g. from
	// pkg/pipeline, which needs to record its own setup/PR-validation phases
	// alongside the validator's). When nil, RunAll constructs its own.
	Timing *TimingCollector
	// SchemaDir, when set, is a pre-extracted kubeconform schema directory
	// (see kubeconform.ExtractSchemas) that the kubeconform lint step reuses
	// instead of extracting its own copy - set by pkg/pipeline's Setup phase,
	// which prefetches schemas once up front (see docs/DEVELOPMENT.md's
	// timing-table section) rather than paying the extraction cost lazily,
	// inside the concurrent Linting phase, on every run. Left empty by
	// callers that don't prefetch (e.g. test/build-yaml), in
	// which case the kubeconform step falls back to its own lazy extraction
	// exactly as before this field existed.
	SchemaDir string
	// UpstreamSchemas controls whether the two upstream schema-remote
	// locations (kubernetes-json-schema CDN and the datree CRDs catalog)
	// are consulted in addition to the local SchemaDir. Off by default
	// so that a CRD absent from the pinned archive is a hard error;
	// enable this flag to restore the legacy additive "fill-in from
	// upstream" behaviour.
	UpstreamSchemas bool
	// PolicyPath, when set, is a pre-prepared Kyverno policy file/dir path
	// (see kyverno.PreparePolicies) that runKyvernoValidation reuses instead
	// of preparing its own copy - same prefetch rationale as SchemaDir, but
	// only populated when the opt-in "kyverno" step (default off) is
	// actually enabled, since preparing policies shells out to `kustomize
	// build` and shouldn't be paid for runs that never use it.
	PolicyPath string
	// Forge is an explicitly selected forge name (e.g. "github", "gitlab");
	// when non-empty it overrides URL-based auto-detection in
	// forge.Detect(), allowing assertion of a specific forge implementation
	// regardless of URL heuristics.
	Forge string
}

// Result carries per-section findings.
type Result struct {
	Sections   []ReportSection
	Status     string
	Blocking   bool
	Check      check.Result
	ReportBody string
	Logger     *logger.Logger
	Timing     *TimingCollector
	// RenderedOverlayCovered holds, for non-app YAML files whose changed paths
	// are related to a scoped overlay, the content-aware coverage result
	// computed by the Build phase: a file is marked true only if at least one
	// of its documents (kind+name) is actually present in that overlay's
	// successfully rendered output. When nil, the Linting phase falls back
	// to the path-based coverByScopedOverlays result.
	RenderedOverlayCovered map[string]bool
	// RenderedKubeconform carries the rendered-pass kubeconform result from
	// runBuildAndPostBuild to the combined "Kubeconform" section composed at
	// the end of runLintAndStaticChecks (RunAll runs the Build/Post-Build
	// phase first, so the rendered result always exists by the time the lint
	// phase composes the section). Nil when the rendered pass did not run
	// (--lint-only, no overlay rendered, or the kubeconform step disabled) -
	// the combined section renders a "Not run" child for that pass then.
	RenderedKubeconform *kubeconform.Result
}

// HasErrorSection reports whether any error-status section exists. Only
// StatusError counts (matching pre-ReportSection-unification behavior) -
// StatusWarning/StatusInfo sections are "worth a look" but don't count as
// a hard failure here, same distinction FailedSectionCount below makes.
func (r *Result) HasErrorSection() bool {
	for _, s := range r.Sections {
		if s.Status == StatusError {
			return true
		}
	}
	return false
}

// FailedSectionCount returns how many Sections have StatusError. Used
// alongside WarnedSectionCount and len(r.Sections) to feed
// Logger.Summary(total, warned, failed int)'s "Sections: N passed, X warned,
// Y failed" line - kept as a method here (rather than a loop inlined at each
// call site) since pkg/logger can't import pkg/validator to compute this
// itself (validator already imports logger).
func (r *Result) FailedSectionCount() int {
	n := 0
	for _, s := range r.Sections {
		if s.Status == StatusError {
			n++
		}
	}
	return n
}

// WarnedSectionCount returns how many Sections have StatusWarning. Used
// alongside FailedSectionCount to feed the summary line.
func (r *Result) WarnedSectionCount() int {
	n := 0
	for _, s := range r.Sections {
		if s.Status == StatusWarning {
			n++
		}
	}
	return n
}

// Failed reports whether this run should be treated as a failure: either
// Blocking is set (Resource Compliance direct findings, or a blocking
// ghost patch - see phases.go), or the run's own Logger recorded any
// Error/ErrorInSection call across any phase (Linting, Static Checks,
// Kustomize Build, ...). This is the single source of truth every CLI
// entry point's exit-code decision should be based on - a check that
// renders ❌ in the report but never calls log.ErrorInSection (a real bug
// found in Kustomize Fix findings: they rendered as StatusError yet never
// set Blocking or logged an error, so "pipeline" returned success despite
// the report showing a hard failure) would otherwise silently never fail
// the run. nil-safe so callers don't need their own nil check first (a
// nil Result - e.g. RunAll itself hard-failed before producing one - is
// never itself a reason to report failure; the caller's own error return
// already covers that case).
func (r *Result) Failed() bool {
	if r == nil {
		return false
	}
	return r.Blocking || (r.Logger != nil && r.Logger.HasFailures())
}

// Workers returns concurrency.
func (o *Options) Workers() int {
	// import in engine.go
	return 0
}

// overlayRef pairs an overlay path with its cluster name.
type overlayRef struct {
	path, cluster string
}

// renderedOverlay pairs a successfully-rendered overlay's YAML with the
// overlay path it came from, so a violation's temp resource file (see
// runKyvernoValidation) can be remapped back to something a reviewer can
// actually open, instead of the resource's bare Kind
// (pkg/lint/kyverno.Violation.File's previous, less useful value).
type renderedOverlay struct {
	overlay string
	data    []byte
}

// hookOutcome is the per-hook result recorded for an app's build-report row.
type hookOutcome int

const (
	hookNotDefined hookOutcome = iota
	hookRan
	hookFailed
)

// appHookResult aggregates one app's hook outcomes across every overlay it
// builds - PRE_BUILD_HOOK/POST_BUILD_HOOK run once per overlay (see
// hook.RunPreBuildHook/RunPostBuildHook's doc comments), so a single app
// with multiple overlays can see a mix of pass/fail; mergeHookOutcome keeps
// the worst (a single failure marks the row ❌ even if other overlays
// passed) so a partial failure is never silently hidden.
type appHookResult struct {
	PreBuild, PostBuild, PostValidate hookOutcome
}

// mergeHookOutcome folds next into current, keeping hookFailed sticky (a
// later success never downgrades an already-recorded failure) and
// otherwise taking the more-informative of the two (hookRan over
// hookNotDefined).
func mergeHookOutcome(current, next hookOutcome) hookOutcome {
	if current == hookFailed || next == hookFailed {
		return hookFailed
	}
	if current == hookRan || next == hookRan {
		return hookRan
	}
	return hookNotDefined
}

// appBuildStrategy pairs the Strategy an app's overlays should be rendered
// with and the set of overlay names excluded from AVP substitution (an
// app's test.sh AVP_EXCLUDE= - see hook.Config.AVPExclude).
type appBuildStrategy struct {
	Strategy overlay.Strategy
	Exclude  map[string]bool
}
