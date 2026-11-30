module github.com/DimaKorshikov/rufuzzy/benchmarks/go_competitors

go 1.23

require (
	github.com/DimaKorshikov/rufuzzy v0.0.0
	github.com/agnivade/levenshtein v1.2.1
	github.com/lithammer/fuzzysearch v1.1.8
	github.com/sahilm/fuzzy v0.1.1
)

require (
	github.com/kylelemons/godebug v1.1.0 // indirect
	golang.org/x/text v0.9.0 // indirect
)

replace github.com/DimaKorshikov/rufuzzy => ../..
