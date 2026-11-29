package rufuzzy

import "testing"

func TestVersionContract(t *testing.T) {
	if Version == "" {
		t.Fatal("Version must not be empty")
	}
	if ABIVersion < 1 {
		t.Fatalf("ABIVersion must be >= 1, got %d", ABIVersion)
	}
	if IndexSchemaVersion < 1 {
		t.Fatalf("IndexSchemaVersion must be >= 1, got %d", IndexSchemaVersion)
	}
	if PhoneticRulesVersion < 1 {
		t.Fatalf("PhoneticRulesVersion must be >= 1, got %d", PhoneticRulesVersion)
	}
}
