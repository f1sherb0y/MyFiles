package app

import (
	"runtime"

	"myfiles/cmd/myfiles/locales"
)

// What the program calls some things differs with the system it runs
// on: Windows has a Recycle Bin and This PC, the others a Trash and a
// computer; and what a setting does is told as it is done there. The
// words are chosen here, from the catalogue.

// windows tells whether the program runs on Windows.
const onWindows = runtime.GOOS == "windows"

// newline ends a line of text put on the clipboard, as the system's
// programs end them.
var newline = map[bool]string{true: "\r\n", false: "\n"}[onWindows]

func wordComputer() string {
	if onWindows {
		return locales.ThisPC()
	}
	return locales.Computer()
}

func wordTrash() string {
	if onWindows {
		return locales.RecycleBin()
	}
	return locales.Trash()
}

func wordTrashEmpty() string {
	if onWindows {
		return locales.TrashEmpty()
	}
	return locales.TrashEmptyOther()
}

func wordTrashEmptyTitle(n int) string {
	if onWindows {
		return locales.TrashEmptyTitle(n)
	}
	return locales.TrashEmptyTitleOther(n)
}

func wordTrashEmptyState() string {
	if onWindows {
		return locales.TrashEmptyState()
	}
	return locales.TrashEmptyStateOther()
}

func wordTrashTitle(what string) string {
	if onWindows {
		return locales.TrashTitle(what)
	}
	return locales.TrashTitleOther(what)
}

func wordConfirmTrash() string {
	if onWindows {
		return locales.SettingsConfirmTrash()
	}
	return locales.SettingsConfirmTrashOther()
}

func wordSearchEverywhere() string {
	if onWindows {
		return locales.SearchEverywhere()
	}
	return locales.SearchEverywhereOther()
}

func wordOpenFoldersHint() string {
	if onWindows {
		return locales.SettingsOpenFoldersHint()
	}
	return locales.SettingsOpenFoldersHintOther()
}

// wordShortcut names the second way the program stands in for the
// system's file manager: its key on Windows, and elsewhere being the one
// other programs ask to show a file in its folder.
func wordShortcut() string {
	if onWindows {
		return locales.SettingsWinE()
	}
	return locales.SettingsShowInFolder()
}

func wordDefaultHint() string {
	if onWindows {
		return locales.SettingsDefaultHint()
	}
	return locales.SettingsDefaultHintOther()
}

func wordIndexHint() string {
	if onWindows {
		return locales.SettingsIndexHint()
	}
	return locales.SettingsIndexHintOther()
}

func wordRulesHint() string {
	if onWindows {
		return locales.SettingsRulesHint()
	}
	return locales.SettingsRulesHintOther()
}

func wordDefaultFailed(ext, err string) string {
	if onWindows {
		return locales.ChooserDefaultFailed(ext, err)
	}
	return locales.ChooserDefaultFailedOther(ext, err)
}

// verbText is what an item the shell made for the system's menu says, in
// the user's language: the shell names such items by a verb. Items of
// other programs say what those programs wrote.
func verbText(verb, text string) string {
	switch verb {
	case "run":
		return locales.MenuRun()
	case "extract":
		return locales.MenuExtract()
	case "scripts":
		return locales.MenuScripts()
	case "compress-zip", "compress-tar":
		// The archive's name is in the text, between the quotes.
		if i, j := indexRune(text, '“'), indexRune(text, '”'); i >= 0 && j > i {
			return locales.MenuCompressTo(text[i+len("“") : j])
		}
	}
	return text
}

func indexRune(s string, r rune) int {
	for i, c := range s {
		if c == r {
			return i
		}
	}
	return -1
}
