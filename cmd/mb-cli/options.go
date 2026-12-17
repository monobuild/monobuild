package main

// Options are the CLI settings from the flags and the MONOBUILD_CLI_* variables
type Options struct {
	Quiet         bool
	NoParallelism bool
	Marker        string
	Limit         string
	NoMise        bool
	MisePath      string
	Daemon        bool
	DaemonAddress string // socket path or https URL of a remote daemon
	DaemonCA      string
	DaemonToken   string
	ClientConfig  string   // ClientConfig is the file with the daemons to choose from; empty: <user config dir>/monobuild/client.json
	Labels        []string // Labels are added to os:<GOOS> and arch:<GOARCH> for a local build
	SkipUnmet     bool
}
