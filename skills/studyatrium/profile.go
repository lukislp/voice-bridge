package studyatrium

import _ "embed"

// profileJSON is the instance profile of ADR 0001, section 3. skill_id and the redirect URIs are
// the values the Alexa developer console shows for the StudyAtrium skill (both public).
//
//go:embed profile.json
var profileJSON []byte

// Profile returns the instance profile as JSON. The caller parses and validates it.
func Profile() []byte { return append([]byte(nil), profileJSON...) }
