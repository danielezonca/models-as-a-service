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

	maasv1alpha1 "github.com/opendatahub-io/models-as-a-service/maas-controller/api/maas/v1alpha1"
)

func (m *mapper) mapSubscriptions() {
	for _, source := range m.sources.subscriptions {
		id := canonicalID(source.ref.Namespace, source.ref.Name)
		m.reportUnknownKeys(source.ref, source.rawSpec, stringSet(
			"owner", "organization", "modelRefs", "tokenMetadata", "priority", "inferencePriority", "guardrails", "rateLimitIdentity",
		), "spec.")

		owner := Owner{
			Users:  subjectUsers(source.spec.Owner.Users),
			Groups: groupReferenceNames(source.spec.Owner.Groups),
		}
		if hasEmpty(source.spec.Owner.Users) {
			m.report.AddWarningf("MaaSSubscription %s contains an empty owner user; it was omitted from the ResourceSet", id)
		}
		if hasEmptyGroup(source.spec.Owner.Groups) {
			m.report.AddWarningf("MaaSSubscription %s contains an empty owner group; it was omitted from the ResourceSet", id)
		}

		modelRefs := make([]string, 0, len(source.spec.ModelRefs))
		for i, ref := range source.spec.ModelRefs {
			prefix := fmt.Sprintf("spec.modelRefs[%d]", i)
			raw := mustRawMapFromList(source.rawSpec, "modelRefs", i)
			m.reportUnknownKeys(source.ref, raw, stringSet("name", "namespace", "tokenRateLimits", "unlimited", "billingRate", "guardrails"), prefix+".")
			if ref.Namespace == "" || ref.Name == "" {
				m.report.AddErrorf("MaaSSubscription %s has an empty modelRef namespace/name; the reference was omitted", id)
				continue
			}
			modelRefs = append(modelRefs, canonicalID(ref.Namespace, ref.Name))
			m.reportSubscriptionModelRefUnsupported(source, prefix, ref)
		}
		modelRefs = sortedModelRefs(modelRefs)
		if len(modelRefs) == 0 {
			m.report.AddWarningf("MaaSSubscription %s has no modelRefs; it grants no models", id)
		}

		subscription := Subscription{
			ID:        id,
			TenantID:  m.tenant,
			Owner:     owner,
			ModelRefs: modelRefs,
			Priority:  source.spec.Priority,
		}
		m.subscriptions[id] = subscription
		m.addMapping(source.ref, TargetRef{Kind: "subscription", ID: id})

		m.reportSubscriptionUnsupported(source)
	}
}

func (m *mapper) reportSubscriptionModelRefUnsupported(source *subscriptionSource, prefix string, ref maasv1alpha1.ModelSubscriptionRef) {
	if len(ref.TokenRateLimits) > 0 {
		m.addUnsupported(source.ref, prefix+".tokenRateLimits", "token rate limits are not enforced or represented in the PoC ResourceSet; preserved here only", tokenRateLimitValues(ref.TokenRateLimits))
	}
	if ref.Unlimited {
		m.addUnsupported(source.ref, prefix+".unlimited", "unlimited token access has no explicit ResourceSet field; the PoC does not enforce token budgets", true)
	}
	if ref.BillingRate != nil {
		m.addUnsupported(source.ref, prefix+".billingRate", "billing rates have no ResourceSet field; preserved here only", map[string]any{
			"perToken": ref.BillingRate.PerToken,
		})
	}
	if len(ref.Guardrails) > 0 {
		m.addUnsupported(source.ref, prefix+".guardrails", "guardrail attachments have no ResourceSet field", guardrailAttachmentValues(ref.Guardrails))
	}
}

func (m *mapper) reportSubscriptionUnsupported(source *subscriptionSource) {
	if source.spec.Organization != nil {
		m.addUnsupported(source.ref, "spec.organization", "the ResourceSet Subscription has no organization field; preserved here only", map[string]any{
			"id": source.spec.Organization.ID,
		})
	}
	if source.spec.TokenMetadata != nil {
		m.addUnsupported(source.ref, "spec.tokenMetadata", "token attribution metadata has no ResourceSet field; preserved here only", map[string]any{
			"organizationId": source.spec.TokenMetadata.OrganizationID,
			"costCenter":     source.spec.TokenMetadata.CostCenter,
			"labels":         source.spec.TokenMetadata.Labels,
		})
	}
	if source.spec.InferencePriority != nil {
		m.addUnsupported(source.ref, "spec.inferencePriority", "inference scheduling priority has no ResourceSet field; preserved here only", *source.spec.InferencePriority)
	}
	if len(source.spec.Guardrails) > 0 {
		m.addUnsupported(source.ref, "spec.guardrails", "guardrail attachments have no ResourceSet field", guardrailAttachmentValues(source.spec.Guardrails))
	}
	if source.spec.RateLimitIdentity != "" {
		m.addUnsupported(source.ref, "spec.rateLimitIdentity", "rate-limit identity has no ResourceSet field; preserved here only", source.spec.RateLimitIdentity)
	} else if source.status.RateLimitIdentity != "" {
		m.addUnsupported(source.ref, "status.rateLimitIdentity", "the controller-selected rate-limit identity has no ResourceSet field; preserved here only", source.status.RateLimitIdentity)
	}

	ownerRaw := rawNestedMap(source.rawSpec, "owner")
	m.reportUnknownKeys(source.ref, ownerRaw, stringSet("users", "groups"), "spec.owner.")
	for i, raw := range rawNestedList(ownerRaw, "groups") {
		m.reportUnknownKeys(source.ref, mustRawMap(raw), stringSet("name"), fmt.Sprintf("spec.owner.groups[%d].", i))
	}
}

func tokenRateLimitValues(limits []maasv1alpha1.TokenRateLimit) []map[string]any {
	values := make([]map[string]any, 0, len(limits))
	for _, limit := range limits {
		values = append(values, map[string]any{
			"limit":  limit.Limit,
			"window": limit.Window,
		})
	}
	return values
}

func guardrailAttachmentValues(attachments []maasv1alpha1.GuardrailAttachment) []map[string]any {
	values := make([]map[string]any, 0, len(attachments))
	for _, attachment := range attachments {
		values = append(values, map[string]any{
			"ref":    attachment.Ref.Name,
			"checks": attachment.Checks,
		})
	}
	return values
}
