package studyatrium

import _ "embed"

// profileJSON is the instance profile of ADR 0001, section 3. The placeholders are replaced
// when the skill exists in the developer console: skill_id, and VENDOR_ID in the redirect URIs.
//
//go:embed profile.json
var profileJSON []byte

// Profile returns the instance profile as JSON. The caller parses and validates it.
func Profile() []byte { return append([]byte(nil), profileJSON...) }
