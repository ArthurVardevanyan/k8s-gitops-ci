package scc

import "testing"

func TestValidateBytes(t *testing.T) {
	tests := []struct {
		name     string
		doc      string
		subjects []string
	}{
		{
			name: "system:authenticated group",
			doc: `apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata:
  name: app-scc
groups:
  - system:authenticated
users:
  - system:serviceaccount:app:sa
`,
			subjects: []string{"system:authenticated"},
		},
		{
			name: "namespace-wide serviceaccounts group",
			doc: `apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata:
  name: app-scc
groups:
  - system:serviceaccounts:app
`,
			subjects: []string{"system:serviceaccounts:app"},
		},
		{
			name: "all serviceaccounts and anonymous user",
			doc: `apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata:
  name: app-scc
groups:
  - system:serviceaccounts
users:
  - system:anonymous
`,
			subjects: []string{"system:serviceaccounts", "system:anonymous"},
		},
		{
			name: "scoped to a single serviceaccount",
			doc: `apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata:
  name: app-scc
groups: []
users:
  - system:serviceaccount:app:sa
`,
		},
		{
			name: "custom group is fine",
			doc: `apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata:
  name: app-scc
groups:
  - app-admins
`,
		},
		{
			name: "non-SCC kind ignored",
			doc: `apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
groups:
  - system:authenticated
`,
		},
		{
			name: "multi-doc",
			doc: `apiVersion: v1
kind: Namespace
metadata:
  name: app
---
apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata:
  name: app-scc
groups:
  - system:authenticated:oauth
`,
			subjects: []string{"system:authenticated:oauth"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := ValidateBytes([]byte(tt.doc), "scc.yaml")
			if len(errs) != len(tt.subjects) {
				t.Fatalf("got %d findings, want %d: %v", len(errs), len(tt.subjects), errs)
			}
			for i, e := range errs {
				if e.Subject != tt.subjects[i] {
					t.Errorf("finding %d subject = %q, want %q", i, e.Subject, tt.subjects[i])
				}
				if e.Name != "app-scc" {
					t.Errorf("finding %d name = %q", i, e.Name)
				}
			}
		})
	}
}

func TestValidateBytes_AnnotationsThreaded(t *testing.T) {
	doc := `apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata:
  name: app-scc
  annotations:
    gitops-ci.k8s.io/exempt-scc-broad-grants: "system:authenticated"
groups:
  - system:authenticated
`
	errs := ValidateBytes([]byte(doc), "scc.yaml")
	if len(errs) != 1 {
		t.Fatalf("expected 1 finding, got %v", errs)
	}
	if got := errs[0].Annotations["gitops-ci.k8s.io/exempt-scc-broad-grants"]; got != "system:authenticated" {
		t.Errorf("annotations not threaded: %v", errs[0].Annotations)
	}
}
