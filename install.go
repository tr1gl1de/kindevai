// Package kindevai holds files from the repository root that the binaries ship.
package kindevai

import _ "embed"

// InstallScript is install.sh: the Control Plane sends it to a server it provisions over SSH (KIN-210), so the
// server runs the installer of this very release.
//
//go:embed install.sh
var InstallScript []byte
