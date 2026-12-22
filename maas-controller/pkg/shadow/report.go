/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package shadow

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// SourceRef identifies one Kubernetes object read from the input directory.
type SourceRef struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	File       string `json:"file,omitempty"`
	// Annotations are used for known provider port/TLS settings. They are
	// deliberately excluded from report JSON to avoid copying arbitrary metadata.
	Annotations map[string]string `json:"-"`
}

// TargetRef identifies one emitted Praxis resource.
type TargetRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// ResourceMapping records the source-to-target relationship for one object.
type ResourceMapping struct {
	Source  SourceRef   `json:"source"`
	Targets []TargetRef `json:"targets,omitempty"`
	Notes   []string    `json:"notes,omitempty"`
}

// TenantRef preserves the MaaS tenant hints that cannot all be represented in
// a single-tenant ResourceSet.
type TenantRef struct {
	Source            SourceRef `json:"source"`
	TenantRef         string    `json:"tenantRef,omitempty"`
	ResolvedTenantRef string    `json:"resolvedTenantRef,omitempty"`
	AppliedTenant     string    `json:"appliedTenant"`
}

// UnsupportedField reports source data that has no field in the target
// ResourceSet. When Value is populated it is a non-secret value preserved for
// the next migration step. Secret contents are never placed in a report.
type UnsupportedField struct {
	Source SourceRef `json:"source"`
	Field  string    `json:"field"`
	Reason string    `json:"reason"`
	Value  any       `json:"value,omitempty"`
}

// MappingReport is the deterministic, secret-safe companion to a ResourceSet.
type MappingReport struct {
	TenantID       string             `json:"tenant_id"`
	InstanceID     string             `json:"instance_id"`
	InputFiles     []string           `json:"input_files"`
	SourceCounts   map[string]int     `json:"source_counts"`
	SecretHandling string             `json:"secret_handling"`
	Notes          []string           `json:"notes,omitempty"`
	Resources      []ResourceMapping  `json:"resources,omitempty"`
	TenantRefs     []TenantRef        `json:"tenant_refs,omitempty"`
	Unsupported    []UnsupportedField `json:"unsupported,omitempty"`
	Warnings       []string           `json:"warnings,omitempty"`
	Errors         []string           `json:"errors,omitempty"`
}

// SortReport canonicalizes every report collection.
func (r *MappingReport) SortReport() {
	sort.Strings(r.InputFiles)
	sort.Slice(r.Resources, func(i, j int) bool {
		return sourceLess(r.Resources[i].Source, r.Resources[j].Source)
	})
	for i := range r.Resources {
		sort.Slice(r.Resources[i].Targets, func(a, b int) bool {
			if r.Resources[i].Targets[a].Kind != r.Resources[i].Targets[b].Kind {
				return r.Resources[i].Targets[a].Kind < r.Resources[i].Targets[b].Kind
			}
			return r.Resources[i].Targets[a].ID < r.Resources[i].Targets[b].ID
		})
		sort.Strings(r.Resources[i].Notes)
	}
	sort.Slice(r.TenantRefs, func(i, j int) bool {
		return sourceLess(r.TenantRefs[i].Source, r.TenantRefs[j].Source)
	})
	sort.Slice(r.Unsupported, func(i, j int) bool {
		if sourceLess(r.Unsupported[i].Source, r.Unsupported[j].Source) {
			return true
		}
		if sourceLess(r.Unsupported[j].Source, r.Unsupported[i].Source) {
			return false
		}
		if r.Unsupported[i].Field != r.Unsupported[j].Field {
			return r.Unsupported[i].Field < r.Unsupported[j].Field
		}
		return r.Unsupported[i].Reason < r.Unsupported[j].Reason
	})
	sort.Strings(r.Notes)
	sort.Strings(r.Warnings)
	sort.Strings(r.Errors)
}

func sourceLess(a, b SourceRef) bool {
	left := strings.Join([]string{a.APIVersion, a.Kind, a.Namespace, a.Name, a.File}, "\x00")
	right := strings.Join([]string{b.APIVersion, b.Kind, b.Namespace, b.Name, b.File}, "\x00")
	return left < right
}

// AddWarning appends a warning once.
func (r *MappingReport) AddWarningf(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if !containsString(r.Warnings, message) {
		r.Warnings = append(r.Warnings, message)
	}
}

// AddError appends an error once.
func (r *MappingReport) AddErrorf(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if !containsString(r.Errors, message) {
		r.Errors = append(r.Errors, message)
	}
}

func containsString(values []string, want string) bool {
	return slices.Contains(values, want)
}
