package validator

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/lint/kubeconform"
)

// kcTestOpts disables schema enforcement so unit tests assert on rendering /
// coverage orchestration rather than the kubeconform schema bundle (which is
// environment-dependent). Schema correctness is covered by
// pkg/lint/kubeconform's own tests.
func kcTestOpts() kubeconform.Options {
	o := kubeconform.DefaultOptions()
	o.IgnoreMissingSchemas = true
	return o
}

// TestValidateRenderedOverlays_SchemaValidatesEachOverlay verifies the
// rendered pass runs kubeconform over each rendered overlay's bytes (the
// AVP/Helm-resolved output the Build YAML phase produced) and merges results.
// Each overlay's data is validated; kubeconform's non-schema-loading options
// keep this deterministic without the full schema bundle.
func TestValidateRenderedOverlays(t *testing.T) {
	t.Parallel()
	rendered := []renderedOverlay{
		{overlay: "appA/overlays/pd01", data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n")},
		{overlay: "appA/overlays/pd02", data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n")},
	}
	res := validateRenderedOverlays(rendered, kcTestOpts(), 2)
	if res == nil {
		t.Fatal("expected a non-nil merged result")
	}
	if res.Invalid > 0 || res.Errors > 0 {
		t.Errorf("unexpected validation failures: %s", res.Summary())
	}
}

// TestValidateRenderedOverlays_EmptyNoError guards that an empty rendered set
// yields an empty, non-nil result without error.
func TestValidateRenderedOverlays_Empty(t *testing.T) {
	t.Parallel()
	res := validateRenderedOverlays(nil, kcTestOpts(), 4)
	if res == nil {
		t.Fatal("expected a non-nil result")
	}
	if res.Valid != 0 || res.Invalid != 0 {
		t.Errorf("expected empty result, got %s", res.Summary())
	}
}

// TestValidateRenderedOverlays_InvalidFlagged verifies schema failures surface
// in the result so the combined "Kubeconform" section can gate on them.
func TestValidateRenderedOverlays_InvalidFlagged(t *testing.T) {
	t.Parallel()
	rendered := []renderedOverlay{
		{overlay: "app/overlays/pd01", data: []byte("apiVersion: v1\nkind: }\nmetadata:\n  name: broken\n")},
	}
	res := validateRenderedOverlays(rendered, kcTestOpts(), 1)
	if res == nil {
		t.Fatal("expected a non-nil result")
	}
	if res.Invalid == 0 && res.Errors == 0 {
		t.Errorf("expected at least one invalid/error for a malformed manifest, got %s", res.Summary())
	}
}

// TestCoverByScopedOverlays exercises the pre-build exclusion: changed files
// participating in a scoped overlay's build chain (its own overlay dir, its
// app base, referenced components) are covered - and will be validated by the
// post-build rendered pass - while unrelated files are left for the raw pass.
func TestCoverByScopedOverlays(t *testing.T) {
	t.Parallel()
	scoped := []overlayRef{
		{path: filepath.ToSlash("app/overlays/pd01"), cluster: "pd01"},
	}
	cases := []struct {
		name string
		file string
		want bool
	}{
		{"overlay dir file", "app/overlays/pd01/kustomization.yaml", true},
		{"base file referenced by overlay", "app/base/cm.yaml", true},
		{"different overlay", "app/overlays/pd02/kustomization.yaml", false},
		{"different app", "other/base/cm.yaml", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := coverByScopedOverlays(scoped, []string{c.file})
			if (got != nil && got[filepath.Clean(c.file)]) != c.want {
				t.Errorf("coverByScopedOverlays(%q) = %v, want %v", c.file, got[c.file], c.want)
			}
		})
	}
}

// TestFilesNotCovered verifies uncovered files are returned for raw
// validation while covered ones are excluded.
func TestFilesNotCovered(t *testing.T) {
	t.Parallel()
	files := []string{"a/base/cm.yaml", "b/overlays/pd01/x.yaml", "b/base/y.yaml"}
	covered := map[string]bool{
		filepath.Clean("b/overlays/pd01/x.yaml"): true,
	}
	got := filesNotCovered(files, covered)
	want := []string{filepath.Clean("a/base/cm.yaml"), filepath.Clean("b/base/y.yaml")}
	if len(got) != len(want) {
		t.Fatalf("filesNotCovered = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("filesNotCovered[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestKubeconformSchemaOpts_PrefetchedDir verifies opts.SchemaDir (from
// pkg/pipeline's Setup prefetch) is honored and no lazy cleanup is returned.
func TestKubeconformSchemaOpts_PrefetchedDir(t *testing.T) {
	t.Parallel()
	opts := Options{SchemaDir: "/tmp/schemas"}
	kcOpts, cleanup := kubeconformSchemaOpts(opts)
	defer cleanup()
	if kcOpts.SchemaDir != "/tmp/schemas" {
		t.Errorf("SchemaDir = %q, want %q", kcOpts.SchemaDir, "/tmp/schemas")
	}
}

// TestKubeconformSchemaOpts_LazyExtract falls back to lazy extraction when no
// SchemaDir is prefetched; the path must never panic and always return a
// callable cleanup regardless of whether extraction succeeds offline.
func TestKubeconformSchemaOpts_LazyExtract(t *testing.T) {
	t.Parallel()
	kcOpts, cleanup := kubeconformSchemaOpts(Options{})
	defer cleanup()
	if kcOpts.SchemaLocations == nil {
		t.Error("expected default schema locations to be set")
	}
}

// TestRunAll_RenderedKubeconformFailureBlocks guards the real bug behind a
// downstream false-green: runBuildAndPostBuild rendered the StatusError for
// invalid rendered manifests but never called log.ErrorInSection for it
// (unlike the raw pass), so res.Logger.HasFailures() - and thus Result.Failed()
// and the "pipeline" exit code - stayed false even with a visibly-❌ section in
// the report. The raw pass deliberately excludes overlay-covered files because
// the rendered pass is authoritative for them, so nothing else caught it
// either. Mirrors TestRunAll_KustomizeFixFindingBlocks's shape: a real RunAll
// over a temp fixture repo. The fixture injects its own strict schema dir via
// Options.SchemaDir so the failure is deterministic and independent of the
// embedded schema bundle's pins; kustomize build is still shelled out to, so
// this needs the real binaries - matching the exec.LookPath+t.Skip pattern
// already used elsewhere in this repo for CLI-wrapping tests.
func TestRunAll_RenderedKubeconformFailureBlocks(t *testing.T) {
	if _, err := exec.LookPath("kustomize"); err != nil {
		t.Skip("kustomize not installed")
	}
	if _, err := exec.LookPath("prettier"); err != nil {
		t.Skip("prettier not installed")
	}
	d := t.TempDir()
	app := filepath.Join(d, "myapp")
	// A strict schema for a fake CR kind: any spec field beyond "size" is
	// rejected (additionalProperties: false), so the fixture below trips
	// rendered schema validation deterministically.
	schemaDir := filepath.Join(t.TempDir(), "schemas")
	mustWrite(t, filepath.Join(schemaDir, "custom-standalone-strict", "widget-example.com-v1beta1.json"), `{
  "type": "object",
  "properties": {
    "apiVersion": {"type": "string"},
    "kind": {"type": "string"},
    "metadata": {"type": "object"},
    "spec": {
      "type": "object",
      "properties": {
        "size": {"type": "integer"}
      },
      "additionalProperties": false
    }
  }
}
`)
	// Every other check is kept clean (canonical kustomization form,
	// namespace set, sync-options annotation) so the schema violation is the
	// ONLY thing that can make Failed() true.
	const kustomizationHeader = "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n"
	mustWrite(t, filepath.Join(app, "base", "kustomization.yaml"), kustomizationHeader+"resources:\n- widget.yaml\n")
	mustWrite(t, filepath.Join(app, "base", "widget.yaml"), `apiVersion: example.com/v1beta1
kind: Widget
metadata:
  name: my-widget
  namespace: default
  annotations:
    argocd.argoproj.io/sync-options: SkipDryRunOnMissingResource=true
spec:
  size: 3
  futureField: true
`)
	mustWrite(t, filepath.Join(app, "overlays", "prod", "kustomization.yaml"), kustomizationHeader+"resources:\n- ../../base\n")
	// Restore the package-level hookBuildRoot (this test is not t.Parallel()
	// because it writes that global - see hook_wiring_test.go), otherwise
	// later tests would build into the t.TempDir() that cleanup deletes.
	prevBuildRoot := hookBuildRoot
	t.Cleanup(func() { hookBuildRoot = prevBuildRoot })
	hookBuildRoot = filepath.Join(t.TempDir(), "builds")

	res, err := RunAll(Options{Dirs: []string{d}, SchemaDir: schemaDir, HookSource: "local"})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	// Assert on the specific section rather than Result.Failed(): unrelated
	// checks in a minimal fixture can also fail the run, which would mask
	// this regression.
	if res.Logger == nil {
		t.Fatal("expected RunAll to return a Logger")
	}
	found := false
	for _, name := range res.Logger.FailedSections() {
		if name == SectionKubeconform {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a rendered kubeconform failure to be recorded as a failed logger section, got %v", res.Logger.FailedSections())
	}
	// The rendered pass' raw result is stashed on the carrier field, and its
	// findings surface nested in the Linting section
	// (Linting → Kubeconform → Rendered overlays), which rolls up to ❌.
	if res.RenderedKubeconform == nil || res.RenderedKubeconform.Invalid == 0 {
		t.Errorf("expected res.RenderedKubeconform to report the invalid Widget, got %+v", res.RenderedKubeconform)
	}
	lint, ok := sectionByName(res.Sections, "Linting")
	if !ok {
		t.Fatal("expected a Linting section")
	}
	if lint.Status != StatusError || !strings.Contains(lint.Body, "Kubeconform") || !strings.Contains(lint.Body, "Widget") {
		t.Errorf("expected the Linting section to roll up the Kubeconform child's invalid Widget, got status %v body:\n%s", lint.Status, lint.Body)
	}
	for _, s := range res.Sections {
		if s.Name == SectionKubeconform {
			t.Errorf("expected no top-level %q section anymore (it nests under Linting), got: %+v", SectionKubeconform, s)
		}
	}
}
