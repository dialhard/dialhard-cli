package version

// Version, Commit, and Date are overridden at release time via -ldflags.
var (
	Version = "1.0.1"
	Commit  = "dev"
	Date    = "unknown"
)

func UserAgent() string {
	return "dialhard-cli/" + Version
}
