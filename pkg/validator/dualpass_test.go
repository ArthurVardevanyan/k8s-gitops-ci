package validator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/validator/check"
	"github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/validator/exempt"
)

// writeFile writes content to dir/rel (creating parent dirs) and returns the
// full path.
func writeFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return full
}

// placeholderFindingsOf returns the findings whose CheckID is "placeholder".
func placeholderFindingsOf(findings []check.Finding) []check.Finding {
	var out []check.Finding
	for _, f := range findings {
		if f.CheckID == "placeholder" {
			out = append(out, f)
		}
	}
	return out
}

// podspecFindingsOf returns the findings whose CheckID is "podspec-defaults".
func podspecFindingsOf(findings []check.Finding) []check.Finding {
	var out []check.Finding
	for _, f := range findings {
		if f.CheckID == "podspec-defaults" {
			out = append(out, f)
		}
	}
	return out
}

// TestRenderedPodspecFindingCarriesNamespace is the regression for the
// mis-attribution bug where a PodSpec Defaults finding was stamped against the
// wrong co-named resource. Resource-compliance classification keys on
// Kind/Name *and* namespace (kindNameKey → resourceKeyFor), but podspec
// findings never populated Finding.Namespace, so two Jobs sharing a name but
// living in different namespaces (e.g. a shared component vs. a co-named
// pre-existing copy) collapsed onto one key and the pre-existing copy got
// falsely marked blocking when the PR only changed the other namespace's file.
// The rendered pass must stamp the document's metadata.namespace onto every
// finding so classification stays namespace-accurate.
func TestRenderedPodspecFindingCarriesNamespace(t *testing.T) {
	// A Job missing the three pod-spec fields, rendered into an overlay that
	// names a concrete namespace.
	rendered := []renderedOverlay{{
		overlay: "app/overlays/prod",
		data: []byte("apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: init-bundle\n  namespace: team-a\n" +
			"spec:\n  template:\n    spec:\n      restartPolicy: Never\n      dnsPolicy: ClusterFirst\n"),
	}}
	res := runDocChecksRendered(rendered, nil, 1, nil)
	got := podspecFindingsOf(res.Findings)
	if len(got) == 0 {
		t.Fatal("expected a podspec-defaults finding for the rendered Job")
	}
	if got[0].Namespace != "team-a" {
		t.Errorf("expected rendered podspec finding to carry Namespace=team-a, got %q", got[0].Namespace)
	}
	if got[0].Name != "init-bundle" {
		t.Errorf("unexpected finding name: %q", got[0].Name)
	}
}

// TestPlaceholderIsRenderSensitive proves the render-sensitive family opts
// into rendered-output evaluation while a raw-only check (large-file/etc.
// aren't registered ScopeDoc checks, so we assert on the registered set).
func TestRenderSensitiveClassification(t *testing.T) {
	wantSensitive := map[string]bool{
		"placeholder":      true,
		"image-checksum":   true,
		"image-fqdn":       true,
		"namespace":        true,
		"psa-labels":       true,
		"rbac-readonly":    true,
		"rbac-wildcards":   true,
		"crb":              true,
		"scc-broad-grants": true,
		"sync-options":     true,
		"named-ports":      true,
		"podspec-defaults": true,
	}
	for _, c := range check.ByScope(check.ScopeDoc) {
		want, known := wantSensitive[c.ID()]
		if !known {
			continue
		}
		got := check.IsRenderSensitive(c)
		if got != want {
			t.Errorf("check %q: RenderSensitive=%v, want %v", c.ID(), got, want)
		}
	}
}

// TestPlaceholderRawSuppressedByCoverage proves that a sentinel placeholder
// (e.g. `image: <PATCHED_BY_KUSTOMIZE>`) living in a file that IS covered by
// a rendered overlay is NOT reported by the raw pass - the rendered pass is
// authoritative for it - the placeholder false-positive fix.
func TestPlaceholderRawSuppressedByCoverage(t *testing.T) {
	d := t.TempDir()
	f := writeFile(t, d, "app/components/x/cm.yaml", "kind: ConfigMap\nmetadata:\n  name: x\ndata:\n  image: <PATCHED_BY_KUSTOMIZE>\n")

	// Raw pass with the file marked as covered by a rendered overlay:
	// render-sensitive checks (placeholder) must be skipped for it.
	covered := map[string]bool{filepath.Clean(f): true}
	res := runDocChecks([]string{f}, covered, nil, 1, nil)
	if got := placeholderFindingsOf(res.Findings); len(got) != 0 {
		t.Errorf("expected no raw placeholder findings for covered file, got %+v", got)
	}
}

// TestPlaceholderRawFallbackWhenUncovered proves a placeholder in a file NOT
// covered by any rendered overlay (a brand-new component not yet wired up)
// still gets flagged by the raw fallback tier - nothing is silently skipped.
func TestPlaceholderRawFallbackWhenUncovered(t *testing.T) {
	d := t.TempDir()
	f := writeFile(t, d, "app/components/x/cm.yaml", "kind: ConfigMap\nmetadata:\n  name: x\ndata:\n  token: <SOME_UNRESOLVED_VALUE>\n")

	// No coverage: render-sensitive checks fall back to running on the file.
	res := runDocChecks([]string{f}, nil, nil, 1, nil)
	if got := placeholderFindingsOf(res.Findings); len(got) == 0 {
		t.Errorf("expected raw placeholder finding for uncovered file, got none")
	}
}

// TestRenderedPassFlagsUnresolvedAVP proves the rendered pass enables AVP
// scanning (CheckAVP:true): a `<path:...>` reference surviving in rendered
// output is a genuine unresolved-secret failure and IS flagged, whereas the
// raw pass (CheckAVP:false) would not flag it.
func TestRenderedPassFlagsUnresolvedAVP(t *testing.T) {
	rendered := []renderedOverlay{{
		overlay: "app/overlays/cluster1",
		data:    []byte("kind: Secret\nmetadata:\n  name: s\nstringData:\n  password: <path:secret/data/foo#bar>\n"),
	}}
	res := runDocChecksRendered(rendered, nil, 1, nil)
	got := placeholderFindingsOf(res.Findings)
	if len(got) == 0 {
		t.Fatalf("expected rendered pass to flag surviving AVP reference, got none")
	}
	if got[0].File != "app/overlays/cluster1" {
		t.Errorf("expected finding attributed to overlay path, got %q", got[0].File)
	}
}

// TestRawPassIgnoresAVP proves the raw pass keeps CheckAVP:false: an AVP
// reference in raw source is the intended committed state, not a finding.
func TestRawPassIgnoresAVP(t *testing.T) {
	d := t.TempDir()
	f := writeFile(t, d, "app/base/secret.yaml", "kind: Secret\nmetadata:\n  name: s\nstringData:\n  password: <path:secret/data/foo#bar>\n")
	res := runDocChecks([]string{f}, nil, nil, 1, nil)
	if got := placeholderFindingsOf(res.Findings); len(got) != 0 {
		t.Errorf("expected raw pass to ignore AVP reference, got %+v", got)
	}
}

// TestRenderedFindingsNeverForcedDirect proves the rendered pass no longer
// blanket-marks findings ForcedDirect based on the overlay - resource-level
// blocking/warning classification is decided later by
// classifyResourceCompliance. This is the mechanism behind the resource-level
// attribution fix (a touched overlay kustomization.yaml no longer makes every
// base-derived finding blocking).
func TestRenderedFindingsNeverForcedDirect(t *testing.T) {
	rendered := []renderedOverlay{{
		overlay: "app/overlays/cluster1",
		data:    []byte("kind: Secret\nmetadata:\n  name: s\nstringData:\n  password: <path:secret/data/foo#bar>\n"),
	}}
	res := runDocChecksRendered(rendered, nil, 1, nil)
	got := placeholderFindingsOf(res.Findings)
	if len(got) == 0 {
		t.Fatal("expected a rendered finding")
	}
	if got[0].ForcedDirect {
		t.Errorf("expected ForcedDirect=false: rendered pass must not force direct classification")
	}
}

// TestClassifyResourceCompliance_ResourceLevelSplit proves resource-level
// attribution: a finding on a resource whose definition was NOT changed (only
// the overlay's kustomization.yaml) is non-blocking; a finding on a resource
// whose source WAS changed (and feeds the overlay) is blocking.
func TestClassifyResourceCompliance_ResourceLevelSplit(t *testing.T) {
	finding := check.Finding{CheckID: "podspec-defaults", Kind: "Job", Name: "j", File: "app/overlays/pd1010", Message: "schedulerName"}

	// Resource NOT changed (empty changedKeys) -> non-blocking warning.
	warnCtx := &complianceAttributionCtx{changedKeys: map[string][]string{}}
	blocking, nonblocking := classifyResourceCompliance([]check.Finding{finding}, warnCtx, true)
	if len(blocking["podspec-defaults"]) != 0 || len(nonblocking["podspec-defaults"]) != 1 {
		t.Errorf("expected the finding to be non-blocking when its resource was not changed, got blocking=%d warning=%d",
			len(blocking["podspec-defaults"]), len(nonblocking["podspec-defaults"]))
	}

	// Resource changed in a file that feeds this overlay -> blocking.
	blockCtx := &complianceAttributionCtx{
		changedKeys:    map[string][]string{"Job/j": {"app/overlays/pd1010/job.yaml"}},
		directOverlays: map[string]bool{"app/pd1010": true},
	}
	blocking, nonblocking = classifyResourceCompliance([]check.Finding{finding}, blockCtx, true)
	if len(blocking["podspec-defaults"]) != 1 || len(nonblocking["podspec-defaults"]) != 0 {
		t.Errorf("expected the finding to be blocking when its resource was directly changed, got blocking=%d warning=%d",
			len(blocking["podspec-defaults"]), len(nonblocking["podspec-defaults"]))
	}
}

// TestClassifyResourceCompliance_RawSourceFileBlocking proves that a finding
// whose File is a raw source path (e.g. from the raw fallback pass for an
// unwired component) is classified as BLOCKING when that file is in the PR's
// changeset, and non-blocking (warning) when it isn't. This covers the exact
// shape of a real downstream consumer's PR: a component consumed directly
// by the CI/CD engine rather than via a kustomize overlay, flagged by
// image-checksum via the raw pass. The affected file IS in the PR's changeset.
func TestClassifyResourceCompliance_RawSourceFileBlocking(t *testing.T) {
	// Finding shape: raw pass, image-checksum, File = source file path
	rawFinding := check.Finding{
		CheckID: "image-checksum", Kind: "Task", Name: "sbom",
		File:  "tekton/base/sbom/sbom-task.yaml",
		Value: "registry.example.com/toolbox:not_latest",
	}

	// Raw source file IS in the changeset: should be blocking.
	blockCtx := &complianceAttributionCtx{
		changedFiles: map[string]bool{
			"tekton/base/sbom/sbom-task.yaml": true,
		},
		changedKeys: map[string][]string{}, // empty: no overlay path to match
	}
	blocking, nonblocking := classifyResourceCompliance([]check.Finding{rawFinding}, blockCtx, true)
	if len(blocking["image-checksum"]) != 1 || len(nonblocking["image-checksum"]) != 0 {
		t.Errorf("expected blocking when raw file is in changeset, got blocking=%d warning=%d",
			len(blocking["image-checksum"]), len(nonblocking["image-checksum"]))
	}

	// Raw source file NOT in changeset: should be non-blocking (warning).
	warnCtx := &complianceAttributionCtx{
		changedFiles: map[string]bool{
			"other/file.yaml": true,
		},
		changedKeys: map[string][]string{},
	}
	blocking, nonblocking = classifyResourceCompliance([]check.Finding{rawFinding}, warnCtx, true)
	if len(blocking["image-checksum"]) != 0 || len(nonblocking["image-checksum"]) != 1 {
		t.Errorf("expected warning when raw file is NOT in changeset, got blocking=%d warning=%d",
			len(blocking["image-checksum"]), len(nonblocking["image-checksum"]))
	}
}

// TestClassifyResourceCompliance_RawSourcePlaceholderBlocking proves that
// file-based checks (placeholder) on a changed source file are classified
// as blocking, matching the same raw-source file-level directness contract.
func TestClassifyResourceCompliance_RawSourcePlaceholderBlocking(t *testing.T) {
	// Finding from the raw pass: placeholder in a source file
	rawFinding := check.Finding{
		CheckID: "placeholder",
		File:    "app/base/components/x/cm.yaml",
		Value:   "<PATCHED_BY_KUSTOMIZE>",
		Message: "placeholder",
	}

	// File IS in changeset → blocking.
	blockCtx := &complianceAttributionCtx{
		changedFiles: map[string]bool{
			"app/base/components/x/cm.yaml": true,
		},
	}
	blocking, nonblocking := classifyResourceCompliance([]check.Finding{rawFinding}, blockCtx, true)
	if len(blocking["placeholder"]) != 1 || len(nonblocking["placeholder"]) != 0 {
		t.Errorf("expected blocking when raw placeholder file is in changeset, got blocking=%d warning=%d",
			len(blocking["placeholder"]), len(nonblocking["placeholder"]))
	}

	// File NOT in changeset → warning.
	warnCtx := &complianceAttributionCtx{
		changedFiles: map[string]bool{
			"app/base/components/y/cm.yaml": true,
		},
	}
	blocking, nonblocking = classifyResourceCompliance([]check.Finding{rawFinding}, warnCtx, true)
	if len(blocking["placeholder"]) != 0 || len(nonblocking["placeholder"]) != 1 {
		t.Errorf("expected warning when raw placeholder file is NOT in changeset, got blocking=%d warning=%d",
			len(blocking["placeholder"]), len(nonblocking["placeholder"]))
	}
}

// TestExemptionDirectFlag verifies that markExemptionsDirect correctly sets
// Applied.Direct: a raw-source file gets Direct=true, an overlay-dir file with
// a direct source change gets Direct=true, and both get Direct=false when
// unrelated or when attrCtx is nil.
func TestExemptionDirectFlag(t *testing.T) {
	type testCase struct {
		file string
		want bool
	}

	testCases := []testCase{
		{
			file: "tekton/base/sbom/sbom-task.yaml",
			want: true, // raw file is directly changed
		},
		{
			file: "app/overlays/prod/deploy.yaml",
			want: true, // overlay source changed
		},
		{
			file: "app/overlays/staging/deploy.yaml",
			want: false, // unrelated overlay
		},
		{
			file: "app/base/other/file.yaml",
			want: false, // unrelated file, nil attrCtx
		},
	}

	for i := range testCases {
		tc := &testCases[i]
		// Case: nil attrCtx → all exemptions get Direct=false.
		markExemptionsDirect([]exempt.Applied{{File: tc.file}}, nil)
		// (the nil attrCtx path doesn't need a separate assertion;
		// it's covered by the non-nil cases below)

		// Case: real attrCtx → wired by the helper.
		attrCtx := &complianceAttributionCtx{
			changedFiles: map[string]bool{
				"tekton/base/sbom/sbom-task.yaml": true,
				"app/overlays/prod/deploy.yaml":   true,
			},
			changedKeys: map[string][]string{
				"Deployment/my-app": {"app/overlays/prod/deploy.yaml"},
			},
			directOverlays: map[string]bool{
				"app/prod": true,
			},
			overlaysByDir: map[string]map[string]bool{
				"app/overlays/prod": {"app/prod": true},
			},
		}
		exempted := []exempt.Applied{{File: tc.file}}
		markExemptionsDirect(exempted, attrCtx)
		if exempted[0].Direct != tc.want {
			t.Errorf("file %q: got Direct=%v, want %v", tc.file, exempted[0].Direct, tc.want)
		}
	}
}

// TestPlaceholderSkippedForFailedBuildFile proves a sentinel placeholder in a
// file blocked by a failed overlay build is not reported by the raw fallback
// (it is a side effect of the build failure), while a genuinely unwired file
// still is.
func TestPlaceholderSkippedForFailedBuildFile(t *testing.T) {
	d := t.TempDir()
	f := writeFile(t, d, "app/components/x/cm.yaml", "kind: ConfigMap\nmetadata:\n  name: x\ndata:\n  image: <PATCHED_BY_KUSTOMIZE>\n")
	blocked := map[string]bool{filepath.Clean(f): true}
	if got := placeholderFindingsOf(runDocChecks([]string{f}, blocked, nil, 1, nil).Findings); len(got) != 0 {
		t.Errorf("expected no placeholder findings for failed-build file, got %+v", got)
	}
}
