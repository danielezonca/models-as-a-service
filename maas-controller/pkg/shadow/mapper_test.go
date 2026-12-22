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
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "update golden ResourceSet and report fixtures")

func TestGoldenMappings(t *testing.T) {
	fixtures := []string{"sample", "alias", "shared-ref", "auth-intersection"}
	for _, fixture := range fixtures {
		t.Run(fixture, func(t *testing.T) {
			options := MapperOptions{TenantID: "tenant-a"}
			if fixture == "sample" {
				// The sample derives its tenant from the MaaSModelRef tenant hints.
				options.TenantID = ""
			}
			resources, report, err := MapDirectory(filepath.Join("testdata", fixture, "input"), options)
			if err != nil {
				t.Fatalf("MapDirectory() error = %v", err)
			}
			if len(report.Errors) > 0 {
				t.Fatalf("mapping errors = %v", report.Errors)
			}
			assertGoldenJSON(t, filepath.Join("testdata", fixture, "resourceset.json"), resources)
			assertGoldenJSON(t, filepath.Join("testdata", fixture, "report.json"), report)
		})
	}
}

func TestSampleMapping(t *testing.T) {
	resources, report, err := MapDirectory(filepath.Join("testdata", "sample", "input"), MapperOptions{})
	if err != nil {
		t.Fatalf("MapDirectory() error = %v", err)
	}
	if resources.TenantID != "tenant-a" {
		t.Fatalf("tenant_id = %q, want tenant-a", resources.TenantID)
	}
	if resources.InstanceID != defaultInstanceID {
		t.Fatalf("instance_id = %q, want %q", resources.InstanceID, defaultInstanceID)
	}

	models := modelsByID(resources.Models)
	upstreams := upstreamsByID(resources.Upstreams)
	qwen := models["llm/qwen3"]
	if qwen.ModelID != "publishers/llm/models/Qwen/Qwen3-0.6B" {
		t.Errorf("qwen model_id = %q", qwen.ModelID)
	}
	if qwen.AuthPolicy != "models-as-a-service/qwen-access" {
		t.Errorf("qwen auth_policy = %q", qwen.AuthPolicy)
	}
	if qwen.Upstream != "llm/qwen3" {
		t.Errorf("qwen upstream = %q", qwen.Upstream)
	}
	if qwen.Kind != "local" {
		t.Errorf("qwen kind = %q", qwen.Kind)
	}

	gpt := models["llm/gpt-4o"]
	if gpt.Upstream != "llm/openai" {
		t.Errorf("gpt upstream = %q", gpt.Upstream)
	}
	if upstreams["llm/openai"].Credential != "llm/openai-api-key" {
		t.Errorf("gpt upstream credential = %q", upstreams["llm/openai"].Credential)
	}
	if gpt.AuthPolicy != "" {
		t.Errorf("gpt auth_policy = %q, want empty for multiple policies", gpt.AuthPolicy)
	}
	if gpt.APIFormat != "openai" {
		t.Errorf("gpt api_format = %q", gpt.APIFormat)
	}

	claude := models["llm/claude"]
	if claude.APIFormat != "messages" {
		t.Errorf("claude api_format = %q", claude.APIFormat)
	}
	if claude.AuthPolicy != "models-as-a-service/claude-access" {
		t.Errorf("claude auth_policy = %q", claude.AuthPolicy)
	}
	if claude.Upstream != "llm/claude" {
		t.Errorf("claude upstream = %q", claude.Upstream)
	}

	claudeUpstream := upstreams["llm/claude"]
	if claudeUpstream.Endpoint.Port != 8443 {
		t.Errorf("claude upstream port = %d, want 8443", claudeUpstream.Endpoint.Port)
	}
	if claudeUpstream.Endpoint.TLS == nil || !claudeUpstream.Endpoint.TLS.Enabled {
		t.Errorf("claude upstream TLS = %#v, want enabled", claudeUpstream.Endpoint.TLS)
	}
	credentials := credentialsByID(resources.UpstreamCredentials)
	anthropicCredential := credentials["llm/anthropic-key"]
	if anthropicCredential.HeaderName != "x-api-key" {
		t.Errorf("anthropic header = %q", anthropicCredential.HeaderName)
	}
	if strings.Contains(anthropicCredential.Source.File, "sk-") {
		t.Errorf("credential source contains secret material: %q", anthropicCredential.Source.File)
	}
	openAICredential := credentials["llm/openai-api-key"]
	if openAICredential.HeaderName != "Authorization" || openAICredential.HeaderPrefix != "Bearer " {
		t.Errorf("openai header = %q %q", openAICredential.HeaderName, openAICredential.HeaderPrefix)
	}

	subscriptions := subscriptionsByID(resources.Subscriptions)
	all := subscriptions["models-as-a-service/all-models"]
	if all.Priority != 10 {
		t.Errorf("priority = %d, want 10", all.Priority)
	}
	wantModelRefs := []string{"llm/claude", "llm/gpt-4o", "llm/qwen3"}
	if strings.Join(all.ModelRefs, ",") != strings.Join(wantModelRefs, ",") {
		t.Errorf("subscription modelRefs = %v, want %v", all.ModelRefs, wantModelRefs)
	}
	if len(subscriptions) != 2 {
		t.Errorf("subscription count = %d, want 2", len(subscriptions))
	}

	unsupported := unsupportedByField(report.Unsupported)
	for _, field := range []string{
		"spec.tokenMetadata",
		"spec.rateLimitIdentity",
		"spec.modelRefs[0].tokenRateLimits",
		"spec.modelRefs[1].unlimited",
		"spec.modelRefs[2].billingRate",
		"spec.meteringMetadata",
		"spec.config",
	} {
		if !unsupported[field] {
			t.Errorf("missing unsupported field %q in report", field)
		}
	}
}

func TestAliasMapping(t *testing.T) {
	resources, report, err := MapDirectory(filepath.Join("testdata", "alias", "input"), MapperOptions{TenantID: "tenant-a"})
	if err != nil {
		t.Fatalf("MapDirectory() error = %v", err)
	}
	if len(report.Errors) > 0 {
		t.Fatalf("mapping errors = %v", report.Errors)
	}
	models := modelsByID(resources.Models)

	local := models["llm/alias-ref"]
	if local.ModelID != "publishers/llm/models/alias/model-x" {
		t.Errorf("local model_id = %q", local.ModelID)
	}
	wantLocalAliases := []string{"alias-ref", "backend-model"}
	if strings.Join(local.Aliases, ",") != strings.Join(wantLocalAliases, ",") {
		t.Errorf("local aliases = %v, want %v", local.Aliases, wantLocalAliases)
	}

	external := models["llm/alias-external"]
	if external.ModelID != "client-facing-name" {
		t.Errorf("external model_id = %q", external.ModelID)
	}
	wantExternalAliases := []string{"alias-external", "external-alias"}
	if strings.Join(external.Aliases, ",") != strings.Join(wantExternalAliases, ",") {
		t.Errorf("external aliases = %v, want %v", external.Aliases, wantExternalAliases)
	}
}

func TestSharedModelRefs(t *testing.T) {
	resources, report, err := MapDirectory(filepath.Join("testdata", "shared-ref", "input"), MapperOptions{TenantID: "tenant-a"})
	if err != nil {
		t.Fatalf("MapDirectory() error = %v", err)
	}
	if len(report.Errors) > 0 {
		t.Fatalf("mapping errors = %v", report.Errors)
	}
	if len(resources.Models) != 1 {
		t.Fatalf("models = %d, want 1", len(resources.Models))
	}
	if len(resources.Upstreams) != 1 {
		t.Fatalf("upstreams = %d, want 1", len(resources.Upstreams))
	}
	if resources.Models[0].AuthPolicy != "tenant-a/shared-access" {
		t.Errorf("shared model auth_policy = %q", resources.Models[0].AuthPolicy)
	}
	if len(resources.Subscriptions) != 2 {
		t.Fatalf("subscriptions = %d, want 2", len(resources.Subscriptions))
	}
	for _, subscription := range resources.Subscriptions {
		if len(subscription.ModelRefs) != 1 || subscription.ModelRefs[0] != "llm/shared-model" {
			t.Errorf("subscription %s modelRefs = %v", subscription.ID, subscription.ModelRefs)
		}
	}
}

func TestAuthPolicyIntersection(t *testing.T) {
	resources, report, err := MapDirectory(filepath.Join("testdata", "auth-intersection", "input"), MapperOptions{TenantID: "tenant-a"})
	if err != nil {
		t.Fatalf("MapDirectory() error = %v", err)
	}
	if len(report.Errors) > 0 {
		t.Fatalf("mapping errors = %v", report.Errors)
	}
	models := modelsByID(resources.Models)
	if models["llm/model-a"].AuthPolicy != "tenant-a/model-a-access" {
		t.Errorf("model-a auth_policy = %q", models["llm/model-a"].AuthPolicy)
	}
	if models["llm/model-b"].AuthPolicy != "" {
		t.Errorf("model-b auth_policy = %q, want empty because no policy grants it", models["llm/model-b"].AuthPolicy)
	}
	if len(resources.AuthPolicies) != 1 || strings.Join(resources.AuthPolicies[0].ModelRefs, ",") != "llm/model-a" {
		t.Errorf("auth policies = %#v", resources.AuthPolicies)
	}
	subscription := resources.Subscriptions[0]
	wantRefs := []string{"llm/model-a", "llm/model-b"}
	if strings.Join(subscription.ModelRefs, ",") != strings.Join(wantRefs, ",") {
		t.Errorf("subscription model refs = %v, want %v", subscription.ModelRefs, wantRefs)
	}
	// The intersection is intentional: the subscription grants model-b, but no
	// auth policy grants it, so Praxis must not make it visible to alice.
}

func TestSecretManifestIsNotEmitted(t *testing.T) {
	resources, report, err := MapDirectory(filepath.Join("testdata", "sample", "input"), MapperOptions{})
	if err != nil {
		t.Fatalf("MapDirectory() error = %v", err)
	}
	resourceJSON, err := json.Marshal(resources)
	if err != nil {
		t.Fatal(err)
	}
	reportJSON, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "sk-live-do-not-emit-this-value" //nolint:gosec // test-only sentinel proving redaction
	if strings.Contains(string(resourceJSON), secret) || strings.Contains(string(reportJSON), secret) {
		t.Fatal("secret value leaked into emitted output")
	}
	if !strings.Contains(string(reportJSON), "Secret") {
		t.Fatal("report should note that Secret input was skipped")
	}
}

func TestDeterministicOutput(t *testing.T) {
	first, firstReport, err := MapDirectory(filepath.Join("testdata", "sample", "input"), MapperOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, secondReport, err := MapDirectory(filepath.Join("testdata", "sample", "input"), MapperOptions{})
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstJSON) != string(secondJSON) {
		t.Fatal("ResourceSet output is not deterministic")
	}
	firstReportJSON, err := json.Marshal(firstReport)
	if err != nil {
		t.Fatal(err)
	}
	secondReportJSON, err := json.Marshal(secondReport)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstReportJSON) != string(secondReportJSON) {
		t.Fatal("report output is not deterministic")
	}
}

func assertGoldenJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	data = append(data, '\n')
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run go test -run TestGoldenMappings -update)", path, err)
	}
	if string(data) != string(want) {
		t.Fatalf("golden mismatch %s\n--- got ---\n%s\n--- want ---\n%s", path, data, want)
	}
}

func modelsByID(models []Model) map[string]Model {
	result := make(map[string]Model, len(models))
	for _, model := range models {
		result[model.ID] = model
	}
	return result
}

func upstreamsByID(upstreams []Upstream) map[string]Upstream {
	result := make(map[string]Upstream, len(upstreams))
	for _, upstream := range upstreams {
		result[upstream.ID] = upstream
	}
	return result
}

func credentialsByID(credentials []UpstreamCredential) map[string]UpstreamCredential {
	result := make(map[string]UpstreamCredential, len(credentials))
	for _, credential := range credentials {
		result[credential.ID] = credential
	}
	return result
}

func subscriptionsByID(subscriptions []Subscription) map[string]Subscription {
	result := make(map[string]Subscription, len(subscriptions))
	for _, subscription := range subscriptions {
		result[subscription.ID] = subscription
	}
	return result
}

func unsupportedByField(fields []UnsupportedField) map[string]bool {
	result := make(map[string]bool, len(fields))
	for _, field := range fields {
		result[field.Field] = true
	}
	return result
}
