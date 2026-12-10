package rufuzzy

const (
	// Version is the semantic version of the rufuzzy library.
	Version = "0.5.6"

	// ABIVersion is the C-ABI contract version exported by capi/librufuzzy (append-only).
	// It is only incremented on breaking C-ABI changes.
	ABIVersion = 1

	// IndexSchemaVersion is the serialized binary index schema version (RFZIDX) supported by Save/Load.
	IndexSchemaVersion = 1

	// PhoneticRulesVersion tracks backward-incompatible changes in canonical phonetic keys
	// (Russian Metaphone, legal-form stripping, model code compaction, and cross-script projection).
	PhoneticRulesVersion = 11
)

// EngineVersionInfo captures all four version contracts in a JSON-serializable struct
// suitable for HTTP API /v1/info endpoints and client compatibility checks.
type EngineVersionInfo struct {
	Version              string `json:"version"`
	ABIVersion           int    `json:"abi_version"`
	IndexSchemaVersion   int    `json:"index_schema_version"`
	PhoneticRulesVersion int    `json:"phonetic_rules_version"`
}

// GetVersionInfo returns the active version contract snapshot of the engine.
func GetVersionInfo() EngineVersionInfo {
	return EngineVersionInfo{
		Version:              Version,
		ABIVersion:           ABIVersion,
		IndexSchemaVersion:   IndexSchemaVersion,
		PhoneticRulesVersion: PhoneticRulesVersion,
	}
}
