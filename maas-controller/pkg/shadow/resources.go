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

// Package shadow maps file-based MaaS custom resources into the Praxis
// standalone gateway ResourceSet contract. It is a shadow-only PoC adapter:
// it never talks to a Kubernetes cluster and never emits secret material.
package shadow

// ResourceSet mirrors praxis-ai-apis gateway::ResourceSet.
//
// Field order and JSON names intentionally follow the Rust serde contract in
// apis/src/gateway/resources.rs. Empty collections are omitted just as the
// Rust skip_serializing_if attributes omit them.
type ResourceSet struct {
	TenantID            string               `json:"tenant_id"`
	InstanceID          string               `json:"instance_id"`
	Upstreams           []Upstream           `json:"upstreams,omitempty"`
	UpstreamCredentials []UpstreamCredential `json:"upstream_credentials,omitempty"`
	AuthPolicies        []AuthPolicy         `json:"auth_policies,omitempty"`
	Models              []Model              `json:"models,omitempty"`
	Subscriptions       []Subscription       `json:"subscriptions,omitempty"`
	APIKeys             []APIKey             `json:"api_keys,omitempty"`
}

// Upstream mirrors gateway::Upstream.
type Upstream struct {
	ID         string           `json:"id"`
	TenantID   string           `json:"tenant_id"`
	Endpoint   UpstreamEndpoint `json:"endpoint"`
	Credential string           `json:"credential,omitempty"`
	Revision   uint64           `json:"revision,omitempty"`
}

// UpstreamEndpoint mirrors gateway::UpstreamEndpoint.
type UpstreamEndpoint struct {
	Host string       `json:"host"`
	Port uint16       `json:"port"`
	TLS  *UpstreamTLS `json:"tls,omitempty"`
}

// UpstreamTLS mirrors gateway::UpstreamTls.
type UpstreamTLS struct {
	Enabled    bool   `json:"enabled"`
	ServerName string `json:"server_name,omitempty"`
}

// UpstreamCredential mirrors gateway::UpstreamCredential. The source is an
// env/file reference only; plaintext is not representable.
type UpstreamCredential struct {
	ID           string       `json:"id"`
	TenantID     string       `json:"tenant_id"`
	DisplayName  string       `json:"display_name"`
	Source       SecretSource `json:"source"`
	HeaderName   string       `json:"header_name,omitempty"`
	HeaderPrefix string       `json:"header_prefix,omitempty"`
	Revision     uint64       `json:"revision,omitempty"`
}

// SecretSource mirrors gateway::SecretSource. Exactly one member must be set.
type SecretSource struct {
	EnvVar string `json:"env_var,omitempty"`
	File   string `json:"file,omitempty"`
}

// AuthPolicy mirrors gateway::AuthPolicy.
type AuthPolicy struct {
	ID        string   `json:"id"`
	TenantID  string   `json:"tenant_id"`
	Users     []string `json:"users,omitempty"`
	Groups    []string `json:"groups,omitempty"`
	ModelRefs []string `json:"model_refs,omitempty"`
	Revision  uint64   `json:"revision,omitempty"`
}

// Model mirrors gateway::Model.
type Model struct {
	ID          string   `json:"id"`
	TenantID    string   `json:"tenant_id"`
	Kind        string   `json:"kind"`
	ModelID     string   `json:"model_id"`
	Aliases     []string `json:"aliases,omitempty"`
	Upstream    string   `json:"upstream"`
	TargetModel string   `json:"target_model"`
	APIFormat   string   `json:"api_format"`
	Credential  string   `json:"credential,omitempty"`
	AuthPolicy  string   `json:"auth_policy,omitempty"`
	Revision    uint64   `json:"revision,omitempty"`
}

// SubjectSet mirrors gateway::SubjectSet.
type SubjectSet struct {
	Users  []string `json:"users,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

// Owner mirrors gateway::Owner.
type Owner = SubjectSet

// Subscription mirrors gateway::Subscription.
type Subscription struct {
	ID         string   `json:"id"`
	TenantID   string   `json:"tenant_id"`
	Owner      Owner    `json:"owner"`
	ModelRefs  []string `json:"model_refs,omitempty"`
	AuthPolicy string   `json:"auth_policy,omitempty"`
	Priority   int32    `json:"priority,omitempty"`
	Revision   uint64   `json:"revision,omitempty"`
}

// APIKey is declared only so ResourceSet can represent an empty API-key list.
// The CR mapper never creates API keys; key-ledger migration is a separate
// shadow fixture.
type APIKey struct {
	ID           string         `json:"id"`
	TenantID     string         `json:"tenant_id"`
	Username     string         `json:"username"`
	Groups       []string       `json:"groups,omitempty"`
	Subscription string         `json:"subscription"`
	KeyHash      string         `json:"key_hash,omitempty"`
	Source       *SecretSource  `json:"source,omitempty"`
	Metadata     APIKeyMetadata `json:"metadata"`
	Status       string         `json:"status,omitempty"`
	Revision     uint64         `json:"revision,omitempty"`
}

// APIKeyMetadata mirrors gateway::ApiKeyMetadata.
type APIKeyMetadata struct {
	Name        string            `json:"name,omitempty"`
	Description string            `json:"description,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	CreatedAt   string            `json:"created_at,omitempty"`
	ExpiresAt   string            `json:"expires_at,omitempty"`
	LastUsedAt  string            `json:"last_used_at,omitempty"`
	Ephemeral   bool              `json:"ephemeral,omitempty"`
}
