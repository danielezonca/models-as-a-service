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

	maasv1alpha1 "github.com/opendatahub-io/models-as-a-service/maas-controller/api/maas/v1alpha1"
)

type objectMeta struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	Annotations map[string]string `json:"annotations"`
}

type rawObject struct {
	APIVersion string          `json:"apiVersion"`
	Kind       string          `json:"kind"`
	Metadata   objectMeta      `json:"metadata"`
	Spec       json.RawMessage `json:"spec"`
	Status     json.RawMessage `json:"status"`
}

type modelRefSource struct {
	ref       SourceRef
	spec      maasv1alpha1.MaaSModelSpec
	status    maasv1alpha1.MaaSModelStatus
	rawSpec   map[string]json.RawMessage
	rawStatus map[string]json.RawMessage
}

type subscriptionSource struct {
	ref       SourceRef
	spec      maasv1alpha1.MaaSSubscriptionSpec
	status    maasv1alpha1.MaaSSubscriptionStatus
	rawSpec   map[string]json.RawMessage
	rawStatus map[string]json.RawMessage
}

type authPolicySource struct {
	ref     SourceRef
	spec    maasv1alpha1.MaaSAuthPolicySpec
	rawSpec map[string]json.RawMessage
}

type legacyExternalModelSource struct {
	ref     SourceRef
	spec    maasv1alpha1.ExternalModelSpec
	status  maasv1alpha1.ExternalModelStatus
	rawSpec map[string]json.RawMessage
}

type inferenceExternalModelSource struct {
	ref     SourceRef
	spec    inferenceExternalModelSpec
	rawSpec map[string]json.RawMessage
}

type inferenceExternalProviderSource struct {
	ref     SourceRef
	spec    inferenceExternalProviderSpec
	rawSpec map[string]json.RawMessage
}

type inferenceExternalModelSpec struct {
	ModelName            string                         `json:"modelName"`
	ExternalProviderRefs []inferenceExternalProviderRef `json:"externalProviderRefs"`
	GatewayRefs          []namespacedObjectReference    `json:"gatewayRefs"`
}

type namespacedObjectReference struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type inferenceExternalProviderRef struct {
	Ref         namespacedObjectReference `json:"ref"`
	TargetModel string                    `json:"targetModel"`
	APIFormat   string                    `json:"apiFormat"`
	Path        string                    `json:"path"`
	Config      map[string]string         `json:"config"`
	Auth        *inferenceProviderAuth    `json:"auth"`
	Weight      *int32                    `json:"weight"`
}

type inferenceExternalProviderSpec struct {
	Provider string                `json:"provider"`
	Endpoint string                `json:"endpoint"`
	Auth     inferenceProviderAuth `json:"auth"`
	Config   map[string]string     `json:"config"`
}

type inferenceProviderAuth struct {
	Type      string          `json:"type"`
	SecretRef secretReference `json:"secretRef"`
}

type secretReference struct {
	Name string `json:"name"`
}

type sourceSet struct {
	modelRefs         []*modelRefSource
	subscriptions     []*subscriptionSource
	authPolicies      []*authPolicySource
	legacyExternal    map[string]*legacyExternalModelSource
	inferenceExternal map[string]*inferenceExternalModelSource
	externalProviders map[string]*inferenceExternalProviderSource
}
