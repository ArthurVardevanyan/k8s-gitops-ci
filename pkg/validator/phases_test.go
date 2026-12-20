package validator

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/convention"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/logger"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/overlay"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/validator/exempt"
)

func TestToIDSet_Empty(t *testing.T) {
	t.Parallel()
	if got := toIDSet(nil); got != nil {
		t.Errorf("expected nil for empty input, got %v", got)
	}
	if got := toIDSet([]string{}); got != nil {
		t.Errorf("expected nil for empty slice, got %v", got)
	}
}

func TestToIDSet_Populated(t *testing.T) {
	t.Parallel()
	set := toIDSet([]string{"sync-options", "golangci"})
	if !set["sync-options"] || !set["golangci"] {
		t.Fatalf("expected both ids present, got %v", set)
	}
	if set["kyverno"] {
		t.Errorf("expected kyverno absent")
	}
}

func TestStepEnabled_DefaultOnStepEnabledByDefault(t *testing.T) {
	t.Parallel()
	if !stepEnabled("sync-options", nil, nil) {
		t.Errorf("default-on step should be enabled with no lists set")
	}
}

func TestStepEnabled_DefaultOnStepDisabledViaDisabledChecks(t *testing.T) {
	t.Parallel()
	disabled := toIDSet([]string{"sync-options"})
	if stepEnabled("sync-options", disabled, nil) {
		t.Errorf("expected sync-options disabled")
	}
	// An unrelated ID must remain enabled.
	if !stepEnabled(stepGolangci, disabled, nil) {
		t.Errorf("expected golangci to remain enabled")
	}
}

func TestStepEnabled_KubeconformDefaultOnDisableableViaDisabledChecks(t *testing.T) {
	t.Parallel()
	if !stepEnabled(stepKubeconform, nil, nil) {
		t.Errorf("kubeconform should default to enabled")
	}
	disabled := toIDSet([]string{stepKubeconform})
	if stepEnabled(stepKubeconform, disabled, nil) {
		t.Errorf("expected kubeconform disabled via DisabledChecks")
	}
}

func TestStepEnabled_DefaultOffStepDisabledByDefault(t *testing.T) {
	t.Parallel()
	if stepEnabled(stepKyverno, nil, nil) {
		t.Errorf("kyverno should default to disabled")
	}
}

func TestStepEnabled_DefaultOffStepEnabledViaEnabledChecks(t *testing.T) {
	t.Parallel()
	enabled := toIDSet([]string{stepKyverno})
	if !stepEnabled(stepKyverno, nil, enabled) {
		t.Errorf("expected kyverno enabled once listed in EnabledChecks")
	}
}

func TestStepEnabled_EnabledChecksHasNoEffectOnDefaultOnSteps(t *testing.T) {
	t.Parallel()
	// Listing a default-on step in EnabledChecks is a no-op - it's already
	// enabled, and only DisabledChecks can turn it off.
	enabled := toIDSet([]string{stepGolangci})
	if !stepEnabled(stepGolangci, nil, enabled) {
		t.Errorf("expected golangci enabled")
	}
	disabled := toIDSet([]string{stepGolangci})
	if stepEnabled(stepGolangci, disabled, enabled) {
		t.Errorf("DisabledChecks must win over an unrelated EnabledChecks entry for a default-on step")
	}
}

// TestResolveEnabledChecks_ExplicitTakesPrecedence guards that a
// caller-supplied Options.EnabledChecks is always used as-is, even when
// DefaultEnabledChecks is also set - the explicit, per-run value must never
// be silently merged with or overridden by the package-level default.
func TestResolveEnabledChecks_ExplicitTakesPrecedence(t *testing.T) {
	old := DefaultEnabledChecks
	DefaultEnabledChecks = []string{"kyverno"}
	defer func() { DefaultEnabledChecks = old }()

	got := resolveEnabledChecks([]string{"other-check"})
	if len(got) != 1 || got[0] != "other-check" {
		t.Errorf("expected explicit EnabledChecks to win, got %v", got)
	}
}

// TestResolveEnabledChecks_FallsBackToDefault guards that an empty
// Options.EnabledChecks falls back to the DefaultEnabledChecks enablement
// seam (the org-injectable override point), rather than always being empty.
func TestResolveEnabledChecks_FallsBackToDefault(t *testing.T) {
	old := DefaultEnabledChecks
	DefaultEnabledChecks = []string{"kyverno"}
	defer func() { DefaultEnabledChecks = old }()

	got := resolveEnabledChecks(nil)
	if len(got) != 1 || got[0] != "kyverno" {
		t.Errorf("expected DefaultEnabledChecks fallback, got %v", got)
	}
}

// TestResolveEnabledChecks_NilDefault guards the zero-value/no-op case: with
// no explicit EnabledChecks and no DefaultEnabledChecks set, the result is
// nil - no behavior change for callers that never touch the seam.
func TestResolveEnabledChecks_NilDefault(t *testing.T) {
	old := DefaultEnabledChecks
	DefaultEnabledChecks = nil
	defer func() { DefaultEnabledChecks = old }()

	if got := resolveEnabledChecks(nil); got != nil {
		t.Errorf("expected nil, got %v", got)
	}
}

// --- lint-tool missing-CLI hard failure -------------------------------------
//
// markdownlint, prettier, shellcheck, and golangci all hard-fail (rather
// than gracefully skip) when their underlying CLI isn't installed - see
// the comment above their runLintStep wiring in phases.go. Each test below
// mirrors the exec.LookPath+t.Skip pattern already used for CLI-wrapping
// tests elsewhere in this repo (e.g. pkg/kustomize/kustomize_test.go's
// TestCheckFix_MissingBinaryIsAHardError): it only runs for real in an
// environment where the tool genuinely isn't installed, skipping itself
// otherwise, since there's no supported way to force exec.LookPath to
// fail for an installed binary without editing PATH process-wide.

func TestRunAll_MarkdownlintMissingCLIBlocks(t *testing.T) {
	if _, err := exec.LookPath("markdownlint"); err == nil {
		t.Skip("markdownlint is installed in this environment; can't exercise the missing-binary path")
	}
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "README.md"), "# Title\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "prettier", "shellcheck", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger == nil || !res.Logger.HasFailures() {
		t.Error("expected a missing markdownlint CLI to be surfaced as a logger failure")
	}
	if !res.Failed() {
		t.Error("expected a missing markdownlint CLI to make Result.Failed() report true")
	}
	var lint ReportSection
	for _, s := range res.Sections {
		if s.Name == "Linting" {
			lint = s
		}
	}
	if lint.Status != StatusError || !strings.Contains(lint.Body, "markdownlint not found in PATH") {
		t.Errorf("expected the Linting section to report the missing markdownlint CLI, got:\n%s", lint.Body)
	}
}

func TestRunAll_PrettierMissingCLIBlocks(t *testing.T) {
	if _, err := exec.LookPath("prettier"); err == nil {
		t.Skip("prettier is installed in this environment; can't exercise the missing-binary path")
	}
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "myapp", "overlays", "prod", "kustomization.yaml"), "resources: []\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "shellcheck", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger == nil || !res.Logger.HasFailures() {
		t.Error("expected a missing prettier CLI to be surfaced as a logger failure")
	}
	if !res.Failed() {
		t.Error("expected a missing prettier CLI to make Result.Failed() report true")
	}
	var lint ReportSection
	for _, s := range res.Sections {
		if s.Name == "Linting" {
			lint = s
		}
	}
	if lint.Status != StatusError || !strings.Contains(lint.Body, "prettier not found in PATH") {
		t.Errorf("expected the Linting section to report the missing prettier CLI, got:\n%s", lint.Body)
	}
}

func TestRunAll_ShellcheckMissingCLIBlocks(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err == nil {
		t.Skip("shellcheck is installed in this environment; can't exercise the missing-binary path")
	}
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "myapp", "overlays", "prod", "kustomization.yaml"), "resources: []\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger == nil || !res.Logger.HasFailures() {
		t.Error("expected a missing shellcheck CLI to be surfaced as a logger failure")
	}
	if !res.Failed() {
		t.Error("expected a missing shellcheck CLI to make Result.Failed() report true")
	}
	var lint ReportSection
	for _, s := range res.Sections {
		if s.Name == "Linting" {
			lint = s
		}
	}
	if lint.Status != StatusError || !strings.Contains(lint.Body, "shellcheck not found in PATH") {
		t.Errorf("expected the Linting section to report the missing shellcheck CLI, got:\n%s", lint.Body)
	}
}

func TestRunAll_ShellcheckMissingCLISkipsWhenNoRelevantFiles(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err == nil {
		t.Skip("shellcheck is installed in this environment; can't exercise the missing-binary path")
	}
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "README.md"), "# Title\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "prettier", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger != nil && res.Logger.HasFailures() {
		t.Error("expected a changeset with no shell-related files to skip shellcheck cleanly, even with the CLI missing")
	}
}

func TestRunAll_GolangciMissingCLIBlocks(t *testing.T) {
	if _, err := exec.LookPath("golangci-lint"); err == nil {
		t.Skip("golangci-lint is installed in this environment; can't exercise the missing-binary path")
	}
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "main.go"), "package main\n\nfunc main() {}\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "shellcheck"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger == nil || !res.Logger.HasFailures() {
		t.Error("expected a missing golangci-lint CLI to be surfaced as a logger failure")
	}
	if !res.Failed() {
		t.Error("expected a missing golangci-lint CLI to make Result.Failed() report true")
	}
	var lint ReportSection
	for _, s := range res.Sections {
		if s.Name == "Linting" {
			lint = s
		}
	}
	if lint.Status != StatusError || !strings.Contains(lint.Body, "golangci-lint not found in PATH") {
		t.Errorf("expected the Linting section to report the missing golangci-lint CLI, got:\n%s", lint.Body)
	}
}

// TestRunAll_MarkdownlintDisabledSkipsCheck guards the opt-out half of the
// hard-fail change above: --disable-checks markdownlint must still work as
// an explicit escape hatch, rendering a "Disabled." child instead of
// running the check at all (and never contributing a failure), exactly
// like kustomize-fix's own disable path.
func TestRunAll_MarkdownlintDisabledSkipsCheck(t *testing.T) {
	d := t.TempDir()
	// Deliberately malformed markdown (a bare URL, which markdownlint's
	// default ruleset flags) - if this ran, it would fail; disabling the
	// check must mean it never runs at all.
	mustWrite(t, filepath.Join(d, "README.md"), "# Title\n\nhttps://example.com\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "shellcheck", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger != nil && res.Logger.HasFailures() {
		t.Error("expected --disable-checks markdownlint to skip the check entirely, not fail")
	}
	var lint ReportSection
	for _, s := range res.Sections {
		if s.Name == "Linting" {
			lint = s
		}
	}
	if !strings.Contains(lint.Body, "Disabled.") {
		t.Errorf("expected the Linting section to show markdownlint as Disabled, got:\n%s", lint.Body)
	}
}

// sectionByName returns the first top-level section with the given name.
func sectionByName(sections []ReportSection, name string) (ReportSection, bool) {
	for _, s := range sections {
		if s.Name == name {
			return s, true
		}
	}
	return ReportSection{}, false
}

// TestRunAll_KubeconformDisabledSkipsCheck guards that kubeconform, like
// every other lint step, actually honors --disable-checks kubeconform.
// kubeconform previously had no stepEnabled gate at all in phases.go - the
// step ran unconditionally regardless of DisabledChecks/EnabledChecks,
// silently making "kubeconform" (despite being a documented, exemptable
// step ID - see exempt.RegisterExemptable("kubeconform")) impossible to
// turn off wholesale, only per-file via EXEMPTIONS=(check=kubeconform,...).
func TestRunAll_KubeconformDisabledSkipsCheck(t *testing.T) {
	d := t.TempDir()
	// A non-Kubernetes YAML file (no kind/apiVersion) - kubeconform would
	// report this as an error ("missing 'kind' key") if the step ran at
	// all; disabling the check must mean it never runs.
	mustWrite(t, filepath.Join(d, "config.yaml"), "foo: bar\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "shellcheck", "golangci", "kubeconform"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger != nil && res.Logger.HasFailures() {
		t.Error("expected --disable-checks kubeconform to skip the check entirely, not fail")
	}
	lint, ok := sectionByName(res.Sections, "Linting")
	if !ok {
		t.Fatal("expected a Linting section")
	}
	if !strings.Contains(lint.Body, "Disabled (--disable-checks kubeconform)") {
		t.Errorf("expected the Linting section to show the Kubeconform child as Disabled (never silent), got:\n%s", lint.Body)
	}
	for _, s := range res.Sections {
		if s.Name == SectionKubeconform {
			t.Errorf("expected no top-level %q section anymore (it nests under Linting), got: %+v", SectionKubeconform, s)
		}
	}
}

// TestRunAll_KubeconformSkipsKnownNonManifestFiles guards that well-known
// non-Kubernetes tooling config files (Taskfile.yml, .golangci.yml, ...)
// never trip kubeconform's "missing 'kind' key" error, even though
// kubeconform itself remains enabled and still validates a real
// Kubernetes manifest changed in the same run.
func TestRunAll_KubeconformSkipsKnownNonManifestFiles(t *testing.T) {
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "Taskfile.yml"), "version: '3'\n")
	mustWrite(t, filepath.Join(d, ".golangci.yml"), "run:\n  timeout: 5m\n")
	mustWrite(t, filepath.Join(d, ".goreleaser.yaml"), "version: 2\n")
	mustWrite(t, filepath.Join(d, ".pre-commit-config.yaml"), "repos: []\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "shellcheck", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger != nil && res.Logger.HasFailures() {
		t.Errorf("expected known non-manifest tooling config files to be skipped by kubeconform, not fail")
	}
}

// TestRunAll_DocChecksSkipKnownNonManifestFiles guards that well-known
// non-Kubernetes tooling config files (Taskfile.yml, .golangci.yml, ...)
// are excluded from compliance doc-checks (placeholder, namespace-scope,
// RBAC, image-check, etc.), not just from kubeconform - sentinel words in
// their descriptions (e.g. "placeholder" in a Taskfile.yml `desc:`) would
// otherwise produce false-positive findings.
func TestRunAll_DocChecksSkipKnownNonManifestFiles(t *testing.T) {
	d := t.TempDir()
	// A desc field containing the word "placeholder" would trigger the
	// sentinel check if Taskfile.yml reached the doc-checks pipeline.
	mustWrite(t, filepath.Join(d, "Taskfile.yml"), "version: '3'\ntasks:\n  build:\n    desc: Pull embedded kyverno policies (placeholder) into policies.tar.gz\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "shellcheck", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger != nil && res.Logger.HasFailures() {
		t.Errorf("expected known non-manifest tooling config files to be skipped by doc checks, not fail with placeholder findings")
	}
}

// TestRunAll_KubeconformSkipsNonManifestFlatYAML guards the content-aware
// gate: flat, non-kustomize/helm YAML with no root apiVersion/kind (an
// Ansible inventory, an NMState config) must be skipped by kubeconform
// rather than tripping "missing 'kind' key", and the skip must surface as a
// non-blocking note in the Kubeconform section (never silent) so a genuinely
// header-less manifest stays visible for a human to catch.
func TestRunAll_KubeconformSkipsNonManifestFlatYAML(t *testing.T) {
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "inventory.yml"), "webservers:\n  vars:\n    http_port: 80\n  hosts:\n    web-0:\n      ansible_host: web-0.example.com\n")
	mustWrite(t, filepath.Join(d, "node-0.example.com.yaml"), "hostname:\n  config: node-0.example.com\ninterfaces:\n  - name: bond0\n    type: vlan\n")

	res, err := RunAll(Options{Dirs: []string{d}, DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "shellcheck", "golangci"}})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if res.Logger != nil && res.Logger.HasFailures() {
		t.Errorf("expected flat non-manifest YAML to be skipped by kubeconform, not fail")
	}
	lint, ok := sectionByName(res.Sections, "Linting")
	if !ok {
		t.Fatal("expected a Linting section")
	}
	if !strings.Contains(lint.Body, "non-manifest") || !strings.Contains(lint.Body, "inventory.yml") {
		t.Errorf("expected the Linting section (Kubeconform child) to surface skipped non-manifest files, got:\n%s", lint.Body)
	}
}

// TestRunAll_VerboseLogsKubeconformRawSelection guards the --verbose-only
// console line listing the raw kubeconform pass' selected files (the
// changed YAML left after every exclusion and the rendered-overlay coverage
// subtraction): a clean raw pass otherwise only ever logs "N valid", with no
// way to attribute those N files to the changeset. Verbose adds the list;
// a non-verbose run must stay silent about it. Captured-stdout technique
// mirrors pkg/pipeline's TestRun_UsesProviderPipelineHeaderForLogHeader.
func TestRunAll_VerboseLogsKubeconformRawSelection(t *testing.T) {
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "pod.yaml"), "apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n  namespace: default\nspec:\n  containers:\n  - name: main\n    image: nginx@sha256:0000000000000000000000000000000000000000000000000000000000000000\n")
	mustWrite(t, filepath.Join(d, "inventory.yml"), "webservers:\n  hosts:\n    web-0:\n      ansible_host: web-0.example.com\n")

	capture := func(verbose bool) string {
		origStdout := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		// Drain concurrently: the pipe buffer is ~64KiB and a full RunAll
		// (plus any lint CLI inheriting the hijacked stdout) easily writes
		// more, which would block the writer forever if we only started
		// reading after w.Close().
		type drained struct {
			out string
			err error
		}
		captured := make(chan drained, 1)
		go func() {
			b, readErr := io.ReadAll(r)
			captured <- drained{string(b), readErr}
		}()
		os.Stdout = w
		// Restore via defer so a t.Fatalf below (or a RunAll panic) can
		// never leave the test binary's stdout hijacked.
		defer func() {
			os.Stdout = origStdout
			_ = r.Close()
		}()
		_, runErr := RunAll(Options{
			Dirs:           []string{d},
			LintOnly:       true,
			Verbose:        verbose,
			DisabledChecks: []string{"kustomize-fix", "markdownlint", "prettier", "shellcheck", "golangci"},
		})
		_ = w.Close()
		if runErr != nil {
			t.Fatalf("RunAll: %v", runErr)
		}
		got := <-captured
		if got.err != nil {
			t.Fatalf("reading captured stdout: %v", got.err)
		}
		return got.out
	}

	verboseOut := capture(true)
	if !strings.Contains(verboseOut, "kubeconform raw: validating") || !strings.Contains(verboseOut, "pod.yaml") {
		t.Errorf("expected --verbose to log the raw kubeconform file selection (with pod.yaml), got:\n%s", verboseOut)
	}
	quietOut := capture(false)
	if strings.Contains(quietOut, "kubeconform raw:") {
		t.Errorf("expected no raw-selection line without --verbose, got:\n%s", quietOut)
	}
}

// --- shellcheck extraction wiring (PR-7) -----------------------------------

func hasShellcheckBinary() bool {
	_, err := exec.LookPath("shellcheck")
	return err == nil
}

func TestWriteShellcheckExtractionReport_TektonAndEmbedded(t *testing.T) {
	t.Parallel()
	if !hasShellcheckBinary() {
		t.Skip("shellcheck not installed; skipping end-to-end test")
	}
	d := t.TempDir()
	taskFile := filepath.Join(d, "task.yaml")
	mustWrite(t, taskFile, `kind: Task
metadata:
  name: build
spec:
  steps:
  - name: build
    script: |
      #!/usr/bin/env bash
      for f in $(ls); do
        echo $f
      done
`)
	deployFile := filepath.Join(d, "deploy.yaml")
	mustWrite(t, deployFile, `kind: Deployment
metadata:
  name: app
spec:
  template:
    spec:
      containers:
      - name: main
        command:
        - bash
        - -c
        - |
          #!/usr/bin/env bash
          for f in $(ls); do
            echo $f
          done
`)
	var sb strings.Builder
	total := writeShellcheckExtractionReport(&sb, "", []string{taskFile, deployFile})
	if total < 6 {
		t.Fatalf("expected at least 6 total violations (3 per script), got %d: %s", total, sb.String())
	}
	// SC2250 (prefer braces) is an opt-in/style-level check: its presence
	// proves --enable=all is live rather than asserting a brittle exact
	// count that can drift across shellcheck versions. SC2086 is a
	// baseline warning-level finding on the shared fixture.
	for _, sc := range []string{"[SC2086]", "[SC2250]"} {
		if !strings.Contains(sb.String(), sc) {
			t.Errorf("expected the report to surface %s, got: %s", sc, sb.String())
		}
	}
	if !strings.Contains(sb.String(), "[Tekton build/build]") {
		t.Errorf("expected a Tekton-labeled report line, got: %s", sb.String())
	}
	if !strings.Contains(sb.String(), "[Deployment/app main]") {
		t.Errorf("expected an embedded-labeled report line, got: %s", sb.String())
	}
}

func TestWriteShellcheckExtractionReport_LabelSuffix(t *testing.T) {
	t.Parallel()
	if !hasShellcheckBinary() {
		t.Skip("shellcheck not installed; skipping end-to-end test")
	}
	d := t.TempDir()
	taskFile := filepath.Join(d, "task.yaml")
	mustWrite(t, taskFile, `kind: Task
metadata:
  name: build
spec:
  steps:
  - name: build
    script: |
      #!/usr/bin/env bash
      for f in $(ls); do
        echo $f
      done
`)
	var sb strings.Builder
	total := writeShellcheckExtractionReport(&sb, " (external)", []string{taskFile})
	if total < 3 {
		t.Fatalf("expected at least 3 violations, got %d", total)
	}
	if !strings.Contains(sb.String(), "[SC2250]") {
		t.Errorf("expected the report to surface SC2250 (proves --enable=all is live), got: %s", sb.String())
	}
	if !strings.Contains(sb.String(), "(external)") {
		t.Errorf("expected the label suffix to appear in the report, got: %s", sb.String())
	}
}

func TestWriteShellcheckExtractionReport_NoFindings(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	f := filepath.Join(d, "cm.yaml")
	mustWrite(t, f, "kind: ConfigMap\nmetadata:\n  name: cm\n")
	var sb strings.Builder
	total := writeShellcheckExtractionReport(&sb, "", []string{f})
	if total != 0 || sb.String() != "" {
		t.Errorf("expected no findings/report for a plain ConfigMap, got total=%d report=%q", total, sb.String())
	}
}

// TestExternalOverlayYAMLFiles_BaseChangeExposesUnchangedOverlayFile
// exercises the direct-vs-external classification's file-set half: a
// change to a shared base file must resolve to the overlay that depends
// on it, and that overlay's own (unchanged) files must show up as
// "external" candidates - while the base file that WAS changed must be
// excluded (it's already covered as "direct").
func TestExternalOverlayYAMLFiles_BaseChangeExposesUnchangedOverlayFile(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	app := filepath.Join(d, "myapp")
	mustWrite(t, filepath.Join(app, "base", "kustomization.yaml"), "resources:\n  - task.yaml\n")
	mustWrite(t, filepath.Join(app, "base", "task.yaml"), "kind: Task\nmetadata:\n  name: build\n")
	mustWrite(t, filepath.Join(app, "overlays", "dev", "kustomization.yaml"), "resources:\n  - ../../base\n")

	changed := []string{filepath.Join(app, "base", "kustomization.yaml")}
	external := externalOverlayYAMLFiles(changed)

	foundOverlayKustomization := false
	for _, f := range external {
		if filepath.Clean(f) == filepath.Clean(filepath.Join(app, "overlays", "dev", "kustomization.yaml")) {
			foundOverlayKustomization = true
		}
		if filepath.Clean(f) == filepath.Clean(changed[0]) {
			t.Errorf("expected the directly-changed file to be excluded from external files, got it in: %v", external)
		}
	}
	if !foundOverlayKustomization {
		t.Errorf("expected the affected overlay's own (unchanged) YAML file to be listed as external, got: %v", external)
	}
}

func TestExternalOverlayYAMLFiles_NoOverlaysAffected(t *testing.T) {
	t.Parallel()
	external := externalOverlayYAMLFiles([]string{"README.md"})
	if len(external) != 0 {
		t.Errorf("expected no external files for a change with no affected overlays, got: %v", external)
	}
}

// TestRunLintAndStaticChecks_LogsDurationSuffix guards a regression where
// each check's "<name>: passed" console line gave no indication of how long
// that check took - unlike the fully-built (but previously unprinted, see
// pkg/validator/timing.go) per-step timing already recorded into the
// TimingCollector for the same checks. Every runLintStep/runStaticStep
// closure now also prints a "(<duration>)" suffix on its terminal pass/fail
// line, using the same time.Since(start) already computed for
// tc.RecordStep - this exercises a real check (config-sort, cheap and
// dependency-free) end-to-end through the logger's file-backed writer to
// assert the suffix actually reaches the printed line, not just the
// TimingCollector.
func TestRunLintAndStaticChecks_LogsDurationSuffix(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	mustWrite(t, filepath.Join(d, "a.yaml"), "kind: Pod\n")
	logPath := filepath.Join(d, "out.log")
	log := logger.NewLogger(true, logPath)
	defer log.Close()

	res := &Result{}
	tc := NewTimingCollector()
	runLintAndStaticChecks([]string{filepath.Join(d, "a.yaml")}, Options{}, res, log, tc, nil)
	log.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	got := string(data)
	durationSuffixRe := regexp.MustCompile(`config-sort check: passed \([0-9µm.a-zµ]*s\)`)
	if !durationSuffixRe.MatchString(got) {
		t.Errorf("expected a '(<duration>)' suffix on the config-sort check line, got:\n%s", got)
	}
}

func TestExcludeScaffoldArtifacts(t *testing.T) {
	t.Parallel()
	in := []string{
		"myapp/overlays/dev/kustomization.yaml",
		".scafctl/configs/myapp.yaml",
		".scafctl/templates/myapp/overlays/kustomization.yaml",
		"other/deployment.yaml",
	}
	got := excludeScaffoldArtifacts(in)
	want := []string{
		"myapp/overlays/dev/kustomization.yaml",
		"other/deployment.yaml",
	}
	if len(got) != len(want) {
		t.Fatalf("excludeScaffoldArtifacts = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestFilterYAML_ExcludesScaffoldTemplates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	manifest := filepath.Join(dir, "app", "overlays", "dev", "kustomization.yaml")
	tpl := filepath.Join(dir, ".scafctl", "templates", "app", "overlays", "k.yaml")
	cfg := filepath.Join(dir, ".scafctl", "configs", "app.yaml")
	for _, p := range []string{manifest, tpl, cfg} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("resources: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := filterYAML([]string{manifest, tpl, cfg})
	// Templates are excluded; configs are valid YAML so filterYAML keeps
	// them (manifest validators exclude configs separately via
	// excludeScaffoldArtifacts).
	for _, f := range got {
		if convention.IsScaffoldTemplate(f) {
			t.Errorf("filterYAML must exclude scaffold templates, got %q", f)
		}
	}
	if len(got) != 2 {
		t.Errorf("expected manifest + config (2), got %v", got)
	}
}

func TestIsInvalidTestdata(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"testdata/invalid/bad.yaml":                      true,
		"pkg/lint/shellcheck/testdata/invalid/c.yaml":    true,
		"a/b/testdata/invalid/bad.yaml":                  true,
		"testdata/good.yaml":                             false,
		"pkg/lint/shellcheck/testdata/cronjob-bash.yaml": false,
		"app/overlays/dev/kustomization.yaml":            false,
		"my-invalid/x.yaml":                              false,
	}
	for in, want := range cases {
		if got := isInvalidTestdata(in); got != want {
			t.Errorf("isInvalidTestdata(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestExcludeInvalidTestdata(t *testing.T) {
	t.Parallel()
	in := []string{
		"pkg/overlay/overlay.go",
		"pkg/lint/shellcheck/testdata/invalid/cronjob-bash.yaml",
		"pkg/validator/static/syncopts/testdata/core-api.yaml", // good/top-level fixture, kept
		"app/overlays/dev/kustomization.yaml",
	}
	got := excludeInvalidTestdata(in)
	want := []string{
		"pkg/overlay/overlay.go",
		"pkg/validator/static/syncopts/testdata/core-api.yaml",
		"app/overlays/dev/kustomization.yaml",
	}
	if len(got) != len(want) {
		t.Fatalf("excludeInvalidTestdata = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestFilterYAML_ExcludesInvalidTestdata(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	manifest := filepath.Join(dir, "app", "overlays", "dev", "kustomization.yaml")
	good := filepath.Join(dir, "pkg", "lint", "shellcheck", "testdata", "job-bash.yaml")
	bad := filepath.Join(dir, "pkg", "lint", "shellcheck", "testdata", "invalid", "cronjob-bash.yaml")
	for _, p := range []string{manifest, good, bad} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("resources: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := filterYAML([]string{manifest, good, bad})
	// Only the testdata/invalid/ fixture is dropped; the top-level "good"
	// fixture is kept.
	if len(got) != 2 {
		t.Errorf("filterYAML must drop only testdata/invalid/ fixtures, got %v", got)
	}
	for _, f := range got {
		if isInvalidTestdata(f) {
			t.Errorf("filterYAML leaked an invalid fixture: %q", f)
		}
	}
}

func TestFilterLargeFileExemptions_FileSelector(t *testing.T) {
	t.Parallel()
	files := []string{"a.bin", "b.bin", "c.bin"}
	selectors := []exempt.Selector{
		{Check: exempt.IDLargeFile, File: "b.bin"},
	}
	got := filterLargeFileExemptions(files, selectors)
	if len(got) != 2 {
		t.Fatalf("expected 2 files after filtering, got %d: %v", len(got), got)
	}
	if got[0] != "a.bin" || got[1] != "c.bin" {
		t.Errorf("unexpected files: %v", got)
	}
}

func TestFilterLargeFileExemptions_DirSelector(t *testing.T) {
	t.Parallel()
	files := []string{"machineConfigs/a.bin", "machineConfigs/b.bin", "other/c.bin"}
	selectors := []exempt.Selector{
		{Check: exempt.IDLargeFile, Dir: "machineConfigs"},
	}
	got := filterLargeFileExemptions(files, selectors)
	if len(got) != 1 || got[0] != "other/c.bin" {
		t.Fatalf("expected 1 file after Dir filtering, got: %v", got)
	}
}

func TestFilterLargeFileExemptions_NoSelectors(t *testing.T) {
	t.Parallel()
	files := []string{"a.bin", "b.bin"}
	got := filterLargeFileExemptions(files, nil)
	if len(got) != 2 || got[0] != "a.bin" || got[1] != "b.bin" {
		t.Errorf("expected all files when no selectors, got: %v", got)
	}
}

func TestFilterLargeFileExemptions_NoMatch(t *testing.T) {
	t.Parallel()
	files := []string{"a.bin", "b.bin"}
	selectors := []exempt.Selector{
		{Check: exempt.IDLargeFile, File: "c.bin"},
	}
	got := filterLargeFileExemptions(files, selectors)
	if len(got) != 2 {
		t.Errorf("expected all files when selector doesn't match, got: %v", got)
	}
}

func TestFilterLargeFileExemptions_PathSuffix(t *testing.T) {
	t.Parallel()
	files := []string{"machineConfigs/desktop/a/gwe.db", "other/b.db"}
	selectors := []exempt.Selector{
		{Check: exempt.IDLargeFile, File: "gwe.db"},
	}
	got := filterLargeFileExemptions(files, selectors)
	if len(got) != 1 || got[0] != "other/b.db" {
		t.Fatalf("expected suffix match to work, got: %v", got)
	}
}

// TestGeneratorInputFiles_RawPassExclusion verifies that a non-manifest YAML
// file referenced by a configMapGenerator/secretGenerator in an app root's
// kustomization.yaml is excluded from the raw pass's non-manifest surfacing.
// This is a regression guard: generator inputs are data payloads embedded
// into a generated ConfigMap/Secret (validated in the rendered pass) and
// should never appear as "non-manifest YAML" noise.
func TestGeneratorInputFiles_RawPassExclusion(t *testing.T) {
	t.Parallel()

	d := t.TempDir()
	// Create a base kustomization.yaml with a configMapGenerator
	// that references a non-manifest file (a config, not a k8s manifest).
	baseDir := filepath.Join(d, "base")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	baseK := filepath.Join(baseDir, "kustomization.yaml")
	if err := os.WriteFile(baseK, []byte(`
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
configMapGenerator:
- name: app-config
  files:
  - litellm.conf
secretGenerator:
- name: app-secret
  envs:
  - .env
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// The generator inputs resolve relative to the kustomization.yaml's
	// directory, so they are at baseDir/litellm.conf and baseDir/.env.
	appRoot := d
	gotInputs := overlay.GeneratorInputFiles(appRoot)
	if len(gotInputs) != 2 {
		t.Fatalf("expected 2 generator inputs (litellm.conf + .env), got %d: %v", len(gotInputs), gotInputs)
	}

	// Build a set like the raw pass does.
	inputSet := make(map[string]bool, len(gotInputs))
	for _, f := range gotInputs {
		inputSet[filepath.ToSlash(filepath.Clean(f))] = true
	}

	// Simulate the raw-pass file list: generator inputs (at the
	// resolved paths matching the kustomization.yaml's base/) + a
	// genuinely non-manifest file (e.g. an Ansible inventory that
	// should still show up as non-manifest).
	nonManifestFiles := []string{
		filepath.Join(baseDir, "litellm.conf"),
		filepath.Join(baseDir, ".env"),
		filepath.Join(appRoot, "ansible-inventory.yml"),
	}
	excluded := excludeGeneratorInputs(nonManifestFiles, inputSet)
	if len(excluded) != 1 || excluded[0] != filepath.Join(appRoot, "ansible-inventory.yml") {
		t.Fatalf("expected only ansible-inventory.yml in excluded list, got: %v", excluded)
	}
}

// TestExcludeGeneratorInputs_NoAppRoots verifies that when there are no
// app roots (changed files outside any app), generatorInputsForChangedFiles
// returns nil so nothing is excluded.
func TestExcludeGeneratorInputs_NoAppRoots(t *testing.T) {
	t.Parallel()
	changed := []string{"random/file.yaml", "random/other.conf"}
	got := generatorInputsForChangedFiles(changed)
	if got != nil {
		t.Errorf("expected nil for non-app-root files, got: %v", got)
	}
}

// TestGeneratorInputFiles_MixedManifestAndNonManifest verifies that files
// with a root kind/apiVersion (true manifests) that happen to be referenced
// as generator input files are still excluded from non-manifest surfacing
// (they were classified as non-manifest by the content gate before reaching
// this exclusion). The generator-input set only affects SkippedNonManifest
// so it is harmless whether a file is a real manifest or not.
func TestGeneratorInputFiles_TrueManifestPreserved(t *testing.T) {
	t.Parallel()

	d := t.TempDir()
	baseDir := filepath.Join(d, "base")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A file that IS a manifest (kind: ConfigMap) but is also referenced
	// by a generator (unusual, but possible).
	litellmConf := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: litellm-conf\n"
	if err := os.WriteFile(filepath.Join(baseDir, "litellm.conf"), []byte(litellmConf), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "kustomization.yaml"), []byte(`
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
configMapGenerator:
- name: app-config
  files:
  - litellm.conf
`), 0o644); err != nil {
		t.Fatal(err)
	}

	gotInputs := overlay.GeneratorInputFiles(d)
	if len(gotInputs) != 1 {
		t.Fatalf("expected 1 input, got %d: %v", len(gotInputs), gotInputs)
	}

	inputSet := make(map[string]bool, len(gotInputs))
	for _, f := range gotInputs {
		inputSet[filepath.ToSlash(filepath.Clean(f))] = true
	}

	// The file is at baseDir/litellm.conf, matching the generator input.
	files := []string{
		filepath.Join(baseDir, "litellm.conf"),
	}
	excluded := excludeGeneratorInputs(files, inputSet)
	// The file matches a generator input, so it is excluded (zero files
	// returned). This is the expected behavior: generator inputs are
	// silently excluded regardless of whether they are true manifests.
	if len(excluded) != 0 {
		t.Errorf("expected 0 files (generator input excluded), got: %v", excluded)
	}
}

func TestFilterYAMLSkipsHelmChartTemplates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		"chart/Chart.yaml":                "name: c\n",
		"chart/templates/deploy.yaml":     "{{ range .Values.items }}\n---\nkind: X\n{{ end }}\n",
		"kustomize/templates/deploy.yaml": "kind: Deployment\n",
	}
	in := make([]string, 0, len(files))
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		in = append(in, p)
	}
	got := filterYAML(in)
	want := map[string]bool{
		filepath.Join(dir, "chart", "Chart.yaml"):                   true,
		filepath.Join(dir, "kustomize", "templates", "deploy.yaml"): true,
	}
	if len(got) != len(want) {
		t.Fatalf("filterYAML = %v, want exactly %v", got, want)
	}
	for _, f := range got {
		if !want[f] {
			t.Errorf("unexpected file kept: %s", f)
		}
	}
}

func TestExcludeHelmChartTemplates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	chartTpl := filepath.Join(dir, "chart", "templates", "deploy.yaml")
	plain := filepath.Join(dir, "app", "templates", "deploy.yaml")
	for p, body := range map[string]string{
		filepath.Join(dir, "chart", "Chart.yaml"): "name: c\n",
		chartTpl: "{{ range .Values.items }}\n{{ end }}\n",
		plain:    "kind: Deployment\n",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := excludeHelmChartTemplates([]string{chartTpl, plain})
	if len(got) != 1 || got[0] != plain {
		t.Fatalf("expected only the non-chart file, got %v", got)
	}
}
