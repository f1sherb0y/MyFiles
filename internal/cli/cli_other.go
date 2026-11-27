//go:build !windows

package cli

// explorerArgs is unset where a slash starts every path: "/root" is a
// folder, and no switch of explorer.exe.
const explorerArgs = false

const usageMore = `      --background        start with no window, to open the next ones at once
                          (where the settings have MyFiles stay ready)
      --quit              end the MyFiles that runs, in the background too

Addresses work as paths do:
  file:///home/ada/notes.txt   ~/Downloads   $HOME/x   shell:Downloads
  trash:///                    the trash
  computer:///                 the disks
`

// fileURLPath is the path a file: URL names: its own, of this machine.
func fileURLPath(host, path string) string { return path }
