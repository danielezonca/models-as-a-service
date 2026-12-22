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

// shadow-adapter is a file-based, shadow-only mapper from MaaS CRs to the
// Praxis standalone gateway ResourceSet contract. It performs no cluster
// reads or writes and no traffic enforcement.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/opendatahub-io/models-as-a-service/maas-controller/pkg/shadow"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("shadow-adapter", flag.ContinueOnError)
	input := flags.String("input", "", "directory containing MaaS YAML/JSON custom resources (required)")
	output := flags.String("output", "", "path for the emitted Praxis ResourceSet JSON, or - for stdout (required)")
	reportPath := flags.String("report", "mapping-report.json", "path for the mapping report JSON, or - for stdout")
	tenantID := flags.String("tenant-id", "", "Praxis tenant ID (defaults to a single MaaS tenant hint, then \"default\")")
	instanceID := flags.String("instance-id", "shadow-adapter", "Praxis instance ID")
	credentialDir := flags.String("credential-mount-dir", "/var/run/secrets/maas", "absolute mount directory used in emitted file credential references")
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "Usage: shadow-adapter -input <dir> -output <resourceset.json> [options]\n\n")
		fmt.Fprintf(flags.Output(), "Maps MaaSModelRef, MaaSSubscription, MaaSAuthPolicy, ExternalModel, and ExternalProvider\n")
		fmt.Fprintf(flags.Output(), "files into a Praxis ResourceSet. No cluster writes, no enforcement, no secret values.\n\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *input == "" || *output == "" {
		flags.Usage()
		return 2
	}
	if *output == "-" && *reportPath == "-" {
		fmt.Fprintln(os.Stderr, "shadow-adapter: -output and -report cannot both be -")
		return 2
	}

	resources, report, err := shadow.MapDirectory(*input, shadow.MapperOptions{
		TenantID:           *tenantID,
		InstanceID:         *instanceID,
		CredentialMountDir: *credentialDir,
	})
	if err != nil {
		if report != nil {
			report.AddErrorf("%v", err)
			_ = writeJSON(*reportPath, report)
		}
		fmt.Fprintf(os.Stderr, "shadow-adapter: %v\n", err)
		return 1
	}

	if err := writeJSON(*output, resources); err != nil {
		fmt.Fprintf(os.Stderr, "shadow-adapter: write ResourceSet: %v\n", err)
		return 1
	}
	if err := writeJSON(*reportPath, report); err != nil {
		fmt.Fprintf(os.Stderr, "shadow-adapter: write mapping report: %v\n", err)
		return 1
	}

	fmt.Fprintf(os.Stderr, "shadow-adapter: wrote %s and %s (%d models, %d subscriptions, %d auth policies, %d upstreams, %d credentials, %d warnings, %d errors)\n",
		*output, *reportPath, len(resources.Models), len(resources.Subscriptions), len(resources.AuthPolicies),
		len(resources.Upstreams), len(resources.UpstreamCredentials), len(report.Warnings), len(report.Errors))
	if len(report.Errors) > 0 {
		return 2
	}
	return 0
}

func writeJSON(destination string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if destination == "-" {
		_, err = os.Stdout.Write(data)
		return err
	}
	return os.WriteFile(destination, data, 0o600)
}
