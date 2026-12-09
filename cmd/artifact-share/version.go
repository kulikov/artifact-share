package main

var (
	version   = "0.0.1-dev"
	gitCommit = "unknown"
	buildDate = "unknown"
)

func Version() string {
	return version + "+" + gitCommit + "/" + buildDate
}
