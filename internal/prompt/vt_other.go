//go:build !windows

package prompt

import "os"

func enableVT(*os.File) {}
