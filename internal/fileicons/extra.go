package fileicons

func init() {
	// Material Icon Theme's manifest maps "ets" via languageIds ("ets": "typescript")
	// rather than fileExtensions, while gen/main.go only reads fileExtensions.
	if _, ok := fileExtensions["ets"]; !ok {
		fileExtensions["ets"] = "typescript"
	}
}
