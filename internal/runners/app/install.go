package app

import (
	"bytes"

	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// InstallInfo is what the Dashboard needs to show a ready "install the runner" command (KIN-266).
type InstallInfo struct {
	Server      string // the first --public-url origin; "": the address the browser uses
	Version     string // the release to pin ("v1.4.0"); "": a dev build, the latest release is installed
	CIWorkloads bool   // the installed release's install.sh knows --ci-workloads
}

// NewInstallInfo derives it from the Control Plane's own release and that release's installer. A dev build installs
// the latest release, whose installer may be older than this script: no optional flag is offered then.
func NewInstallInfo(publicOrigin, version string, installer []byte) InstallInfo {
	info := InstallInfo{Server: publicOrigin}
	if r, ok := domain.ParseRelease(version); ok {
		info.Version = "v" + r.String()
		info.CIWorkloads = bytes.Contains(installer, []byte("\n  --ci-workloads "))
	}
	return info
}
