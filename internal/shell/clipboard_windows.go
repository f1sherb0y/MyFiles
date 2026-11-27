package shell

import (
	"encoding/binary"

	"golang.org/x/sys/windows"
)

// cutFormat is the clipboard format Explorer reads to tell a cut from a
// copy: one DROPEFFECT, as 32 bits.
const cutFormat = "Preferred DropEffect"

// The effects of a drop (DROPEFFECT_).
const (
	dropEffectCopy = 1
	dropEffectMove = 2
	dropEffectLink = 4
)

func cutMarks(_ []string, cut bool) []Mark {
	effect := uint32(dropEffectCopy | dropEffectLink)
	if cut {
		effect = dropEffectMove
	}
	return []Mark{{cutFormat, binary.LittleEndian.AppendUint32(nil, effect)}}
}

func cutFormats() []string { return []string{cutFormat} }

func wasCut(read func(string) []byte) bool {
	data := read(cutFormat)
	return len(data) >= 4 && binary.LittleEndian.Uint32(data)&dropEffectMove != 0
}

// The system has its own menu for files, and its own window of their
// properties.
const hasContextMenu, hasProperties = true, true

func describe(string) (Details, error) { return Details{}, ErrUnsupported }

func measure(string, <-chan struct{}, func(int, int64)) (int, int64) { return 0, 0 }

func serve(Requests) func() { return func() {} }

var procCoInternetSetFeatureEnabled = windows.NewLazySystemDLL("urlmon.dll").NewProc("CoInternetSetFeatureEnabled")

// quiet turns off the click the shell's own views and the web controls
// make when they go to a folder or a page in this process. The system has
// no switch for the beeps of unhandled keys: a window makes none when it
// handles the key messages that would.
func warm() {}

const hasBackground = false

func setAutostart(string, bool) error { return ErrUnsupported }

func quiet() {
	const (
		featureDisableNavigationSounds = 21
		setFeatureOnProcess            = 0x2
	)
	if procCoInternetSetFeatureEnabled.Find() != nil {
		return
	}
	procCoInternetSetFeatureEnabled.Call(featureDisableNavigationSounds, setFeatureOnProcess, 1)
}
