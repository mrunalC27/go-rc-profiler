package extractor

import "testing"

func TestWorkloadVersionIsLeftOutWhenNotGiven(t *testing.T) {
	workload := workloadSection(GeneratedOptions{WorkloadURI: "urn:example:x"})
	if _, has := workload["version"]; has || workload["uri"] != "urn:example:x" {
		t.Fatalf("%v", workload)
	}
	workload = workloadSection(GeneratedOptions{WorkloadURI: "urn:example:x", WorkloadVersion: "1.0.0"})
	if workload["version"] != "1.0.0" {
		t.Fatalf("%v", workload)
	}
}