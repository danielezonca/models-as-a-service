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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

const (
	maasGroup      = "maas.opendatahub.io"
	inferenceGroup = "inference.opendatahub.io"
)

// LoadDirectory reads every YAML/JSON document below dir. It never contacts a
// cluster and never copies Secret data into the source set or report.
func LoadDirectory(dir string, report *MappingReport) (*sourceSet, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat input directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("input path %q is not a directory", dir)
	}

	files, err := inputFiles(dir)
	if err != nil {
		return nil, err
	}

	if report.SourceCounts == nil {
		report.SourceCounts = map[string]int{}
	}
	sources := &sourceSet{
		legacyExternal:    map[string]*legacyExternalModelSource{},
		inferenceExternal: map[string]*inferenceExternalModelSource{},
		externalProviders: map[string]*inferenceExternalProviderSource{},
	}
	seen := map[string]string{}

	for _, path := range files {
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil, fmt.Errorf("relative path for %q: %w", path, err)
		}
		rel = filepath.ToSlash(rel)
		documents, err := decodeDocuments(path)
		if err != nil {
			return nil, err
		}
		fileUsed := false
		for _, document := range documents {
			if len(bytes.TrimSpace(document)) == 0 {
				continue
			}
			expanded, err := expandList(document)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", rel, err)
			}
			for _, item := range expanded {
				used, err := loadObject(item, rel, sources, seen, report)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", rel, err)
				}
				fileUsed = fileUsed || used
			}
		}
		if fileUsed {
			report.InputFiles = append(report.InputFiles, rel)
		}
	}
	return sources, nil
}

func inputFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".yaml", ".yml", ".json":
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk input directory: %w", err)
	}
	sort.Strings(files)
	return files, nil
}

func decodeDocuments(path string) ([]json.RawMessage, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer file.Close()

	decoder := utilyaml.NewYAMLOrJSONDecoder(file, 4096)
	var documents []json.RawMessage
	for {
		var raw json.RawMessage
		err := decoder.Decode(&raw)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode %q: %w", path, err)
		}
		documents = append(documents, raw)
	}
	return documents, nil
}

func expandList(document json.RawMessage) ([]json.RawMessage, error) {
	var header rawObject
	if err := json.Unmarshal(document, &header); err != nil {
		return nil, fmt.Errorf("decode object header: %w", err)
	}
	if header.Kind != "List" && !strings.HasSuffix(header.Kind, "List") {
		return []json.RawMessage{document}, nil
	}
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(document, &list); err != nil {
		return nil, fmt.Errorf("decode %s: %w", header.Kind, err)
	}
	return list.Items, nil
}

func loadObject(document json.RawMessage, file string, sources *sourceSet, seen map[string]string, report *MappingReport) (bool, error) {
	var header rawObject
	if err := json.Unmarshal(document, &header); err != nil {
		return false, fmt.Errorf("decode object: %w", err)
	}
	if header.Kind == "" {
		return false, nil
	}

	group := apiGroup(header.APIVersion)
	if header.Kind == "Secret" {
		report.AddWarningf("skipped Secret %s/%s in %s: secret values are never read", header.Metadata.Namespace, header.Metadata.Name, file)
		return true, nil
	}
	if !knownKind(group, header.Kind) {
		report.AddWarningf("skipped unsupported kind %s %q in %s", header.APIVersion, header.Kind, file)
		return false, nil
	}

	key := strings.Join([]string{group, header.Kind, header.Metadata.Namespace, header.Metadata.Name}, "/")
	if previous, exists := seen[key]; exists {
		report.AddErrorf("duplicate %s %s/%s in %s (already read from %s)", header.Kind, header.Metadata.Namespace, header.Metadata.Name, file, previous)
		return true, nil
	}
	seen[key] = file

	ref := SourceRef{
		APIVersion:  header.APIVersion,
		Kind:        header.Kind,
		Namespace:   header.Metadata.Namespace,
		Name:        header.Metadata.Name,
		File:        file,
		Annotations: header.Metadata.Annotations,
	}
	report.SourceCounts[header.APIVersion+"/"+header.Kind]++

	specMap, err := rawMap(header.Spec)
	if err != nil {
		return false, fmt.Errorf("decode %s %s/%s spec: %w", header.Kind, header.Metadata.Namespace, header.Metadata.Name, err)
	}
	statusMap, err := rawMap(header.Status)
	if err != nil {
		return false, fmt.Errorf("decode %s %s/%s status: %w", header.Kind, header.Metadata.Namespace, header.Metadata.Name, err)
	}

	switch {
	case group == maasGroup && header.Kind == "MaaSModelRef":
		typed := &modelRefSource{ref: ref, rawSpec: specMap, rawStatus: statusMap}
		if err := json.Unmarshal(header.Spec, &typed.spec); err != nil {
			return false, fmt.Errorf("decode MaaSModelRef spec: %w", err)
		}
		if len(header.Status) > 0 {
			if err := json.Unmarshal(header.Status, &typed.status); err != nil {
				return false, fmt.Errorf("decode MaaSModelRef status: %w", err)
			}
		}
		sources.modelRefs = append(sources.modelRefs, typed)
	case group == maasGroup && header.Kind == "MaaSSubscription":
		typed := &subscriptionSource{ref: ref, rawSpec: specMap, rawStatus: statusMap}
		if err := json.Unmarshal(header.Spec, &typed.spec); err != nil {
			return false, fmt.Errorf("decode MaaSSubscription spec: %w", err)
		}
		if len(header.Status) > 0 {
			if err := json.Unmarshal(header.Status, &typed.status); err != nil {
				return false, fmt.Errorf("decode MaaSSubscription status: %w", err)
			}
		}
		sources.subscriptions = append(sources.subscriptions, typed)
	case group == maasGroup && header.Kind == "MaaSAuthPolicy":
		typed := &authPolicySource{ref: ref, rawSpec: specMap}
		if err := json.Unmarshal(header.Spec, &typed.spec); err != nil {
			return false, fmt.Errorf("decode MaaSAuthPolicy spec: %w", err)
		}
		sources.authPolicies = append(sources.authPolicies, typed)
	case group == maasGroup && header.Kind == "ExternalModel":
		typed := &legacyExternalModelSource{ref: ref, rawSpec: specMap}
		if err := json.Unmarshal(header.Spec, &typed.spec); err != nil {
			return false, fmt.Errorf("decode ExternalModel spec: %w", err)
		}
		if len(header.Status) > 0 {
			if err := json.Unmarshal(header.Status, &typed.status); err != nil {
				return false, fmt.Errorf("decode ExternalModel status: %w", err)
			}
		}
		sources.legacyExternal[objectKey(ref.Namespace, ref.Name)] = typed
	case group == inferenceGroup && header.Kind == "ExternalModel":
		typed := &inferenceExternalModelSource{ref: ref, rawSpec: specMap}
		if err := json.Unmarshal(header.Spec, &typed.spec); err != nil {
			return false, fmt.Errorf("decode inference ExternalModel spec: %w", err)
		}
		sources.inferenceExternal[objectKey(ref.Namespace, ref.Name)] = typed
	case group == inferenceGroup && header.Kind == "ExternalProvider":
		typed := &inferenceExternalProviderSource{ref: ref, rawSpec: specMap}
		if err := json.Unmarshal(header.Spec, &typed.spec); err != nil {
			return false, fmt.Errorf("decode ExternalProvider spec: %w", err)
		}
		sources.externalProviders[objectKey(ref.Namespace, ref.Name)] = typed
	}
	return true, nil
}

func apiGroup(apiVersion string) string {
	group, _, found := strings.Cut(apiVersion, "/")
	if !found {
		return ""
	}
	return group
}

func knownKind(group, kind string) bool {
	switch group {
	case maasGroup:
		switch kind {
		case "MaaSModelRef", "MaaSSubscription", "MaaSAuthPolicy", "ExternalModel":
			return true
		}
	case inferenceGroup:
		switch kind {
		case "ExternalModel", "ExternalProvider":
			return true
		}
	}
	return false
}

func rawMap(raw json.RawMessage) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return map[string]json.RawMessage{}, nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	return values, nil
}

func objectKey(namespace, name string) string {
	return namespace + "/" + name
}
