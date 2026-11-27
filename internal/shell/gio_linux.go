package shell

import (
	"errors"
	"image"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The desktop's own libraries are loaded as the program runs, with no
// cgo: GLib and GIO know the types of files, the programs that open them
// and the settings; gdk-pixbuf reads pictures, an icon theme's SVG among
// them. All three are where GTK is, which the program's windows need. A
// machine without them, as one that runs the tests of what needs none,
// gets errors and empty answers rather than a crash: have reports whether
// they are there.

type ptr = uintptr

var (
	gioOnce sync.Once
	gioErr  error

	gFree       func(p ptr)
	gErrorFree  func(e ptr)
	gListFree   func(l ptr)
	gListAppend func(l, data ptr) ptr
	gStrfreev   func(v ptr)

	gObjectUnref func(o ptr)

	gContentTypeGuess           func(filename *byte, data unsafe.Pointer, size uintptr, uncertain *int32) ptr
	gContentTypeGetDescription  func(t *byte) ptr
	gContentTypeGetIcon         func(t *byte) ptr
	gContentTypeIsA             func(t, super *byte) bool
	gContentTypeCanBeExecutable func(t *byte) bool
	gThemedIconGetNames         func(icon ptr) ptr

	gFileNewForPath         func(path *byte) ptr
	gFileQueryInfo          func(file ptr, attrs *byte, flags uint32, cancel ptr, err *ptr) ptr
	gFileInfoGetContentType func(info ptr) ptr

	gAppInfoGetAll                func() ptr
	gAppInfoGetAllForType         func(t *byte) ptr
	gAppInfoGetRecommendedForType func(t *byte) ptr
	gAppInfoGetDefaultForType     func(t *byte, uris bool) ptr
	gAppInfoGetDefaultForScheme   func(scheme *byte) ptr
	gAppInfoGetID                 func(info ptr) ptr
	gAppInfoGetDisplayName        func(info ptr) ptr
	gAppInfoShouldShow            func(info ptr) bool
	gAppInfoLaunchURIs            func(info, uris, ctx ptr, err *ptr) bool
	gAppInfoSetAsDefaultForType   func(info ptr, t *byte, err *ptr) bool
	gDesktopAppInfoNew            func(id *byte) ptr
	gDesktopAppInfoNewFromFile    func(path *byte) ptr
	gDesktopAppInfoGetFilename    func(info ptr) ptr
	gDesktopAppInfoGetString      func(info ptr, key *byte) ptr
	gDesktopAppInfoGetCategories  func(info ptr) ptr
	gDesktopAppInfoGetNoDisplay   func(info ptr) bool

	gSettingsSchemaSourceGetDefault func() ptr
	gSettingsSchemaSourceLookup     func(source ptr, id *byte, recursive bool) ptr
	gSettingsSchemaHasKey           func(schema ptr, key *byte) bool
	gSettingsSchemaUnref            func(schema ptr)
	gSettingsNew                    func(id *byte) ptr
	gSettingsGetString              func(settings ptr, key *byte) ptr

	pixbufOnce sync.Once
	pixbufErr  error

	gdkPixbufNewFromFileAtScale func(path *byte, w, h int32, keep bool, err *ptr) ptr
	gdkPixbufNewFromFile        func(path *byte, err *ptr) ptr
	gdkPixbufGetWidth           func(p ptr) int32
	gdkPixbufGetHeight          func(p ptr) int32
	gdkPixbufGetRowstride       func(p ptr) int32
	gdkPixbufGetNChannels       func(p ptr) int32
	gdkPixbufGetHasAlpha        func(p ptr) bool
	gdkPixbufGetBitsPerSample   func(p ptr) int32
	gdkPixbufGetPixels          func(p ptr) ptr
	gdkPixbufApplyOrientation   func(p ptr) ptr
	gdkPixbufGetFileInfo        func(path *byte, w, h *int32) ptr
)

func dlopen(names ...string) (ptr, error) {
	var last error
	for _, n := range names {
		h, err := purego.Dlopen(n, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err == nil {
			return h, nil
		}
		last = err
	}
	return 0, last
}

// bind gives fn the function of a name in a library, and reports whether
// the library has it.
func bind(lib ptr, fn any, name string) bool {
	sym, err := purego.Dlsym(lib, name)
	if err != nil || sym == 0 {
		return false
	}
	purego.RegisterFunc(fn, sym)
	return true
}

// have loads GLib and GIO, once, and reports whether they are there.
func have() bool {
	gioOnce.Do(func() {
		glib, err := dlopen("libglib-2.0.so.0")
		if err != nil {
			gioErr = err
			return
		}
		gobject, err := dlopen("libgobject-2.0.so.0")
		if err != nil {
			gioErr = err
			return
		}
		gio, err := dlopen("libgio-2.0.so.0")
		if err != nil {
			gioErr = err
			return
		}
		ok := true
		need := func(lib ptr, fn any, name string) {
			if !bind(lib, fn, name) {
				ok = false
				gioErr = errors.New("shell: the system's libraries lack " + name)
			}
		}
		need(glib, &gFree, "g_free")
		need(glib, &gErrorFree, "g_error_free")
		need(glib, &gListFree, "g_list_free")
		need(glib, &gListAppend, "g_list_append")
		need(glib, &gStrfreev, "g_strfreev")
		need(gobject, &gObjectUnref, "g_object_unref")
		need(gio, &gContentTypeGuess, "g_content_type_guess")
		need(gio, &gContentTypeGetDescription, "g_content_type_get_description")
		need(gio, &gContentTypeGetIcon, "g_content_type_get_icon")
		need(gio, &gContentTypeIsA, "g_content_type_is_a")
		need(gio, &gContentTypeCanBeExecutable, "g_content_type_can_be_executable")
		need(gio, &gThemedIconGetNames, "g_themed_icon_get_names")
		need(gio, &gFileNewForPath, "g_file_new_for_path")
		need(gio, &gFileQueryInfo, "g_file_query_info")
		need(gio, &gFileInfoGetContentType, "g_file_info_get_content_type")
		need(gio, &gAppInfoGetAll, "g_app_info_get_all")
		need(gio, &gAppInfoGetAllForType, "g_app_info_get_all_for_type")
		need(gio, &gAppInfoGetRecommendedForType, "g_app_info_get_recommended_for_type")
		need(gio, &gAppInfoGetDefaultForType, "g_app_info_get_default_for_type")
		need(gio, &gAppInfoGetDefaultForScheme, "g_app_info_get_default_for_uri_scheme")
		need(gio, &gAppInfoGetID, "g_app_info_get_id")
		need(gio, &gAppInfoGetDisplayName, "g_app_info_get_display_name")
		need(gio, &gAppInfoShouldShow, "g_app_info_should_show")
		need(gio, &gAppInfoLaunchURIs, "g_app_info_launch_uris")
		need(gio, &gAppInfoSetAsDefaultForType, "g_app_info_set_as_default_for_type")
		need(gio, &gDesktopAppInfoNew, "g_desktop_app_info_new")
		need(gio, &gDesktopAppInfoNewFromFile, "g_desktop_app_info_new_from_filename")
		need(gio, &gDesktopAppInfoGetFilename, "g_desktop_app_info_get_filename")
		need(gio, &gDesktopAppInfoGetString, "g_desktop_app_info_get_string")
		need(gio, &gDesktopAppInfoGetCategories, "g_desktop_app_info_get_categories")
		need(gio, &gDesktopAppInfoGetNoDisplay, "g_desktop_app_info_get_nodisplay")
		need(gio, &gSettingsSchemaSourceGetDefault, "g_settings_schema_source_get_default")
		need(gio, &gSettingsSchemaSourceLookup, "g_settings_schema_source_lookup")
		need(gio, &gSettingsSchemaHasKey, "g_settings_schema_has_key")
		need(gio, &gSettingsSchemaUnref, "g_settings_schema_unref")
		need(gio, &gSettingsNew, "g_settings_new")
		need(gio, &gSettingsGetString, "g_settings_get_string")
		if ok {
			bindBus(glib, gobject, gio)
		}
	})
	return gioErr == nil
}

// havePixbuf loads gdk-pixbuf, once, and reports whether it is there.
func havePixbuf() bool {
	pixbufOnce.Do(func() {
		if !have() {
			pixbufErr = gioErr
			return
		}
		lib, err := dlopen("libgdk_pixbuf-2.0.so.0")
		if err != nil {
			pixbufErr = err
			return
		}
		for name, fn := range map[string]any{
			"gdk_pixbuf_new_from_file_at_scale":     &gdkPixbufNewFromFileAtScale,
			"gdk_pixbuf_new_from_file":              &gdkPixbufNewFromFile,
			"gdk_pixbuf_get_width":                  &gdkPixbufGetWidth,
			"gdk_pixbuf_get_height":                 &gdkPixbufGetHeight,
			"gdk_pixbuf_get_rowstride":              &gdkPixbufGetRowstride,
			"gdk_pixbuf_get_n_channels":             &gdkPixbufGetNChannels,
			"gdk_pixbuf_get_has_alpha":              &gdkPixbufGetHasAlpha,
			"gdk_pixbuf_get_bits_per_sample":        &gdkPixbufGetBitsPerSample,
			"gdk_pixbuf_get_pixels":                 &gdkPixbufGetPixels,
			"gdk_pixbuf_apply_embedded_orientation": &gdkPixbufApplyOrientation,
			"gdk_pixbuf_get_file_info":              &gdkPixbufGetFileInfo,
		} {
			if !bind(lib, fn, name) {
				pixbufErr = errors.New("shell: gdk-pixbuf lacks " + name)
				return
			}
		}
	})
	return pixbufErr == nil
}

// cs is a copy of s that ends in a NUL, for C.
func cs(s string) *byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return &b[0]
}

// goStr copies a C string.
func goStr(p ptr) string {
	if p == 0 {
		return ""
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	n := 0
	for *(*byte)(unsafe.Add(base, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(base), n))
}

// takeStr copies a C string GLib allocated, and frees it.
func takeStr(p ptr) string {
	s := goStr(p)
	if p != 0 {
		gFree(p)
	}
	return s
}

// at reads a pointer's worth at an offset of a C structure.
func at(p ptr, off uintptr) ptr {
	return *(*ptr)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&p)), off))
}

// strv copies a NULL-ended array of C strings, which stays the
// library's.
func strv(p ptr) []string {
	var out []string
	for i := uintptr(0); p != 0; i++ {
		s := at(p, i*unsafe.Sizeof(ptr(0)))
		if s == 0 {
			break
		}
		out = append(out, goStr(s))
	}
	return out
}

// gErr makes an error of a GError, and frees it.
func gErr(e ptr) error {
	if e == 0 {
		return nil
	}
	// struct GError { GQuark domain; gint code; gchar *message; }
	msg := goStr(at(e, 8))
	gErrorFree(e)
	return errors.New(msg)
}

// each calls fn with every element of a GList, then frees the list: the
// elements are fn's to release.
func each(list ptr, fn func(data ptr)) {
	for l := list; l != 0; l = at(l, 8) { // GList: data, next, prev
		fn(at(l, 0))
	}
	if list != 0 {
		gListFree(list)
	}
}

// setting reads a string of the desktop's settings, "" for a schema or a
// key that is not there: GSettings ends the program when asked for one.
func setting(schema, key string) string {
	if !have() {
		return ""
	}
	source := gSettingsSchemaSourceGetDefault()
	if source == 0 {
		return ""
	}
	sc := gSettingsSchemaSourceLookup(source, cs(schema), true)
	if sc == 0 {
		return ""
	}
	has := gSettingsSchemaHasKey(sc, cs(key))
	gSettingsSchemaUnref(sc)
	if !has {
		return ""
	}
	s := gSettingsNew(cs(schema))
	if s == 0 {
		return ""
	}
	defer gObjectUnref(s)
	return takeStr(gSettingsGetString(s, cs(key)))
}

// loadPicture reads a picture file, an SVG among them, into premultiplied
// RGBA: fit into a box of px pixels, in its proportions, or as large as
// it is when px is 0. upscale lets a picture smaller than the box grow to
// it, as an icon drawn for another size does.
func loadPicture(path string, px int, upscale bool) (*image.RGBA, error) {
	if !havePixbuf() {
		return nil, pixbufErr
	}
	var gerr ptr
	var pix ptr
	switch {
	case px <= 0:
		pix = gdkPixbufNewFromFile(cs(path), &gerr)
	default:
		w, h := int32(px), int32(px)
		if !upscale {
			var fw, fh int32
			if gdkPixbufGetFileInfo(cs(path), &fw, &fh) != 0 && fw > 0 && fh > 0 && fw <= w && fh <= h {
				// Small enough as it is.
				w, h = fw, fh
			}
		}
		pix = gdkPixbufNewFromFileAtScale(cs(path), w, h, true, &gerr)
	}
	if pix == 0 {
		return nil, gErr(gerr)
	}
	// A photograph the camera held on its side.
	if turned := gdkPixbufApplyOrientation(pix); turned != 0 {
		gObjectUnref(pix)
		pix = turned
	}
	defer gObjectUnref(pix)
	return pixbufImage(pix)
}

// pixbufImage copies a pixbuf's pixels, which are RGB or RGBA with the
// colours not multiplied by the alpha.
func pixbufImage(pix ptr) (*image.RGBA, error) {
	w, h := int(gdkPixbufGetWidth(pix)), int(gdkPixbufGetHeight(pix))
	stride, n := int(gdkPixbufGetRowstride(pix)), int(gdkPixbufGetNChannels(pix))
	pixels := gdkPixbufGetPixels(pix)
	if w <= 0 || h <= 0 || pixels == 0 || gdkPixbufGetBitsPerSample(pix) != 8 || n < 3 || n > 4 {
		return nil, errors.New("shell: a picture of a kind that cannot be shown")
	}
	alpha := gdkPixbufGetHasAlpha(pix) && n == 4
	// The last row may end before its stride does.
	src := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&pixels))), (h-1)*stride+w*n)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := src[y*stride:]
		dst := out.Pix[y*out.Stride:]
		for x := range w {
			r, g, b := row[x*n], row[x*n+1], row[x*n+2]
			a := byte(255)
			if alpha {
				a = row[x*n+3]
				if a != 255 {
					r = byte((uint32(r)*uint32(a) + 127) / 255)
					g = byte((uint32(g)*uint32(a) + 127) / 255)
					b = byte((uint32(b)*uint32(a) + 127) / 255)
				}
			}
			dst[x*4], dst[x*4+1], dst[x*4+2], dst[x*4+3] = r, g, b, a
		}
	}
	return out, nil
}

// ptrOf is a C string's address, as an element of a list of them.
func ptrOf(b *byte) ptr { return uintptr(unsafe.Pointer(b)) }
