package platform

// Dirs holds the CloudFerry directories of the current user. Every path
// already includes the "cloudferry" element (for example Config is
// ~/.config/cloudferry), except Home.
type Dirs struct {
	Home    string // the user's home directory
	Config  string // configuration files
	State   string // journal, logs, engine working state
	Data    string // local trash and other user data
	Runtime string // sockets and lock files
}
