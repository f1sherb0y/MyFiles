package cli

import "strings"

// explorerArgs has the switches of explorer.exe read: other programs pass
// them to whatever opens folders.
const explorerArgs = true

const usageMore = `
The arguments of Windows' explorer.exe work too:
  /select,<path>          open the folder of path and choose it there
  /root,<path>  /e,<path> open the folder
  /n  /separate           open a new window
  shell:Downloads, ::{20D04FE0-3AEA-1069-A2D8-08002B30309D}, file:///C:/...
`

// fileURLPath is the path a file: URL names: a share for one with a
// host, and a drive without the slash before its letter.
func fileURLPath(host, path string) string {
	if host != "" && !strings.EqualFold(host, "localhost") {
		return `\\` + host + path
	}
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		return path[1:]
	}
	return path
}
