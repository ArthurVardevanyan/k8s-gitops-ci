// Package scc validates OpenShift SecurityContextConstraints for grants
// that hand the SCC to every identity on the cluster (or every
// ServiceAccount in a namespace) instead of the specific workload it was
// written for.
package scc

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// BroadGroups lists group names that, when present in an SCC's `groups`,
// grant the SCC to effectively everyone on the cluster. Override at
// process startup to tighten or relax the default set.
var BroadGroups = []string{
	"system:authenticated",
	"system:authenticated:oauth",
	"system:unauthenticated",
	"system:serviceaccounts",
}

// BroadGroupPrefixes lists group-name prefixes treated as broad. The
// default flags `system:serviceaccounts:<namespace>`, which grants the
// SCC to every ServiceAccount in a namespace rather than one workload.
var BroadGroupPrefixes = []string{
	"system:serviceaccounts:",
}

// BroadUsers lists user names in an SCC's `users` that are treated as
// broad grants.
var BroadUsers = []string{
	"system:anonymous",
}

// ValidationError records a broad SCC grant.
type ValidationError struct {
	File, Kind, Name string
	// Field is "groups" or "users".
	Field string
	// Subject is the offending group/user name; it is also the value an
	// exemption annotation must name.
	Subject     string
	Message     string
	Annotations map[string]string
}

func (e ValidationError) String() string {
	return fmt.Sprintf("%s: %s %q %s: %s", e.File, e.Kind, e.Name, e.Field, e.Message)
}

// ValidateBytes validates SecurityContextConstraints from multi-doc YAML.
func ValidateBytes(data []byte, source string) []ValidationError {
	var errs []ValidationError
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); err != nil {
			if !errors.Is(err, io.EOF) && bytes.Contains(data, []byte("SecurityContextConstraints")) {
				// yaml.v3 cannot resume after a decode error, so surface it
				// rather than silently reporting the remaining documents clean.
				errs = append(errs, ValidationError{
					File: source, Kind: "(unparsed)", Name: "(unparsed)", Field: "yaml",
					Message: fmt.Sprintf("could not parse YAML; remaining documents were not checked for broad SCC grants: %v", err),
				})
			}
			break
		}
		if len(doc.Content) == 0 {
			continue
		}
		mapping := doc.Content[0]
		if mapping.Kind != yaml.MappingNode {
			continue
		}
		if str(findKey(mapping, "kind")) != "SecurityContextConstraints" {
			continue
		}
		if !strings.HasPrefix(str(findKey(mapping, "apiVersion")), "security.openshift.io/") {
			continue
		}
		name, annotations := meta(mapping)
		for _, g := range seq(findKey(mapping, "groups")) {
			if isBroadGroup(g) {
				errs = append(errs, ValidationError{
					File: source, Kind: "SecurityContextConstraints", Name: name,
					Field: "groups", Subject: g, Annotations: annotations,
					Message: fmt.Sprintf("group %q grants this SCC far beyond the intended workload; grant it to a specific ServiceAccount (RBAC `use` verb or `users`) instead", g),
				})
			}
		}
		for _, u := range seq(findKey(mapping, "users")) {
			if isBroadUser(u) {
				errs = append(errs, ValidationError{
					File: source, Kind: "SecurityContextConstraints", Name: name,
					Field: "users", Subject: u, Annotations: annotations,
					Message: fmt.Sprintf("user %q grants this SCC far beyond the intended workload; grant it to a specific ServiceAccount instead", u),
				})
			}
		}
	}
	return errs
}

func isBroadGroup(g string) bool {
	for _, b := range BroadGroups {
		if g == b {
			return true
		}
	}
	for _, p := range BroadGroupPrefixes {
		if strings.HasPrefix(g, p) {
			return true
		}
	}
	return false
}

func isBroadUser(u string) bool {
	if u == "*" {
		return true
	}
	for _, b := range BroadUsers {
		if u == b {
			return true
		}
	}
	return false
}

func meta(mapping *yaml.Node) (name string, annotations map[string]string) {
	name = "(unnamed)"
	m := findKey(mapping, "metadata")
	if m == nil || m.Kind != yaml.MappingNode {
		return name, nil
	}
	if n := str(findKey(m, "name")); n != "" {
		name = n
	}
	if a := findKey(m, "annotations"); a != nil && a.Kind == yaml.MappingNode {
		annotations = make(map[string]string, len(a.Content)/2)
		for i := 0; i+1 < len(a.Content); i += 2 {
			annotations[a.Content[i].Value] = a.Content[i+1].Value
		}
	}
	return name, annotations
}

func seq(n *yaml.Node) []string {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		if c.Kind == yaml.ScalarNode {
			out = append(out, c.Value)
		}
	}
	return out
}

func str(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return n.Value
}

func findKey(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}
