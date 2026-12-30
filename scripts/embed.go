// Package scripts embeds the repository's PowerShell checks so the Windows
// installer can run them without a checkout beside the executable.
package scripts

import _ "embed"

//go:embed verify-locally.ps1
var VerifyLocally []byte
