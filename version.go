package main

import (
	"fmt"
	"runtime/debug"
)

// Set at build time by make.sh, make.ps1 and the Makefile (-X main.Version=...).
var (
	Version = ""
	Build   = ""
	Commit  = ""
	BuiltAt = ""
)

// fullVersion is Version with the CI build number as its patch: "1.0.57";
// "1.0" for a local build, "" with no version baked in.
func fullVersion() string {
	if Version == "" || Build == "" {
		return Version
	}
	return Version + "." + Build
}

// versionString is "gh-action 1.0.2 (abc1234 built at 2026-10-05T12:00:00Z)".
// What isn't injected at build time falls back to what the go tool embeds
// (the commit) or "unknown".
func versionString() string {
	version := fullVersion()
	if version == "" {
		version = "dev"
	}
	commit := Commit
	if commit == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" && len(setting.Value) >= 7 {
					commit = setting.Value[:7]
				}
			}
		}
	}
	if commit == "" {
		commit = "unknown"
	}
	builtAt := BuiltAt
	if builtAt == "" {
		builtAt = "unknown"
	}
	return fmt.Sprintf("gh-action %s (%s built at %s)", version, commit, builtAt)
}
