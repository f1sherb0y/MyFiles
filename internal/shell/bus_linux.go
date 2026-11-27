package shell

import (
	"errors"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Other programs ask the desktop's file manager to show a folder, or a
// file in its folder, over the session's message bus: the name
// org.freedesktop.FileManager1, whoever has it. A browser's "Show in
// folder" is such a call. The program takes the name while it runs, and
// the bus starts it for the name when it is registered to be started
// (see default_linux.go).

const (
	busName  = "org.freedesktop.FileManager1"
	busPath  = "/org/freedesktop/FileManager1"
	busIface = `<node><interface name="org.freedesktop.FileManager1">
<method name="ShowFolders"><arg type="as" name="URIs" direction="in"/><arg type="s" name="StartupId" direction="in"/></method>
<method name="ShowItems"><arg type="as" name="URIs" direction="in"/><arg type="s" name="StartupId" direction="in"/></method>
<method name="ShowItemProperties"><arg type="as" name="URIs" direction="in"/><arg type="s" name="StartupId" direction="in"/></method>
</interface></node>`
)

var (
	busOK bool

	gBusGetSync                     func(kind int32, cancel ptr, err *ptr) ptr
	gDBusNodeInfoNewForXML          func(xml *byte, err *ptr) ptr
	gDBusConnectionRegisterObject   func(conn ptr, path *byte, iface ptr, vtable unsafe.Pointer, data, free ptr, err *ptr) uint32
	gDBusConnectionUnregisterObject func(conn ptr, id uint32) bool
	gBusOwnNameOnConnection         func(conn ptr, name *byte, flags uint32, acquired, lost, data, free ptr) uint32
	gBusUnownName                   func(id uint32)
	gDBusConnectionCallSync         func(conn ptr, dest, path, iface, method *byte, params, replyType ptr, flags uint32, timeout int32, cancel ptr, err *ptr) ptr
	gDBusMethodInvocationReturn     func(invocation, value ptr)
	gVariantGetChildValue           func(v ptr, i uintptr) ptr
	gVariantGetStrv                 func(v ptr, n *uintptr) ptr
	gVariantUnref                   func(v ptr)

	busMu       sync.Mutex
	busRequests Requests
	busCall     ptr
	// busTable is GDBusInterfaceVTable: the call, two for properties, and
	// room the library keeps.
	busTable [11]ptr
)

func bindBus(glib, gobject, gio ptr) {
	busOK = bind(gio, &gBusGetSync, "g_bus_get_sync") &&
		bind(gio, &gDBusNodeInfoNewForXML, "g_dbus_node_info_new_for_xml") &&
		bind(gio, &gDBusConnectionRegisterObject, "g_dbus_connection_register_object") &&
		bind(gio, &gDBusConnectionUnregisterObject, "g_dbus_connection_unregister_object") &&
		bind(gio, &gBusOwnNameOnConnection, "g_bus_own_name_on_connection") &&
		bind(gio, &gBusUnownName, "g_bus_unown_name") &&
		bind(gio, &gDBusConnectionCallSync, "g_dbus_connection_call_sync") &&
		bind(gio, &gDBusMethodInvocationReturn, "g_dbus_method_invocation_return_value") &&
		bind(glib, &gVariantGetChildValue, "g_variant_get_child_value") &&
		bind(glib, &gVariantGetStrv, "g_variant_get_strv") &&
		bind(glib, &gVariantUnref, "g_variant_unref")
}

// sessionBus is the session's message bus, 0 where there is none.
func sessionBus() (ptr, error) {
	if !have() || !busOK {
		return 0, errors.New("shell: the desktop's message bus cannot be reached")
	}
	const session = 2 // G_BUS_TYPE_SESSION
	var gerr ptr
	conn := gBusGetSync(session, 0, &gerr)
	if conn == 0 {
		return 0, gErr(gerr)
	}
	return conn, nil
}

// busMethod answers a call of the interface: on the thread the program's
// windows are on, where the bus's messages are read.
func busMethod(conn, sender, path, iface, method, params, invocation, data ptr) {
	name := goStr(method)
	var paths []string
	if list := gVariantGetChildValue(params, 0); list != 0 {
		var n uintptr
		arr := gVariantGetStrv(list, &n)
		for _, uri := range strv(arr) {
			if p, ok := pathOfURI(uri); ok {
				paths = append(paths, p)
			}
		}
		if arr != 0 {
			gFree(arr)
		}
		gVariantUnref(list)
	}
	gDBusMethodInvocationReturn(invocation, 0)
	busMu.Lock()
	r := busRequests
	busMu.Unlock()
	if len(paths) == 0 {
		return
	}
	switch name {
	case "ShowFolders":
		if r.ShowFolders != nil {
			r.ShowFolders(paths)
		}
	case "ShowItems":
		if r.ShowItems != nil {
			r.ShowItems(paths)
		}
	case "ShowItemProperties":
		if r.Properties != nil {
			r.Properties(paths)
		}
	}
}

func serve(r Requests) (stop func()) {
	conn, err := sessionBus()
	if err != nil {
		return func() {}
	}
	busMu.Lock()
	busRequests = r
	if busCall == 0 {
		busCall = purego.NewCallback(busMethod)
		busTable[0] = busCall
	}
	busMu.Unlock()
	var gerr ptr
	node := gDBusNodeInfoNewForXML(cs(busIface), &gerr)
	if node == 0 {
		_ = gErr(gerr)
		return func() {}
	}
	// struct GDBusNodeInfo { gint ref_count; gchar *path; GDBusInterfaceInfo **interfaces; … }
	iface := at(at(node, 16), 0)
	object := gDBusConnectionRegisterObject(conn, cs(busPath), iface, unsafe.Pointer(&busTable[0]), 0, 0, &gerr)
	if object == 0 {
		_ = gErr(gerr)
		return func() {}
	}
	// The name is taken from a file manager that lets it go, and waited
	// for behind one that does not: G_BUS_NAME_OWNER_FLAGS_ALLOW_REPLACEMENT
	// and _REPLACE.
	owner := gBusOwnNameOnConnection(conn, cs(busName), 1|2, 0, 0, 0, 0)
	return func() {
		gBusUnownName(owner)
		gDBusConnectionUnregisterObject(conn, object)
	}
}

// busReload has the bus read again which programs it starts for which
// names.
func busReload() {
	conn, err := sessionBus()
	if err != nil {
		return
	}
	var gerr ptr
	reply := gDBusConnectionCallSync(conn, cs("org.freedesktop.DBus"), cs("/org/freedesktop/DBus"),
		cs("org.freedesktop.DBus"), cs("ReloadConfig"), 0, 0, 0, 2000, 0, &gerr)
	if reply != 0 {
		gVariantUnref(reply)
	} else {
		_ = gErr(gerr)
	}
}
