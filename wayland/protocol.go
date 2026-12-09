package wayland

// This file centralises the wire-level protocol facts: interface names,
// request/event opcodes, argument signatures and the advertised globals. All
// opcode numbers and signature orders follow the stable Wayland protocol and
// xdg-shell stable v6. Keeping them in one table makes the dispatcher in
// server.go almost entirely data-driven.

// Interface names used in wl_registry.bind and error reporting.
const (
	ifaceDisplay           = "wl_display"
	ifaceRegistry          = "wl_registry"
	ifaceCallback          = "wl_callback"
	ifaceCompositor        = "wl_compositor"
	ifaceRegion            = "wl_region"
	ifaceSurface           = "wl_surface"
	ifaceSHM               = "wl_shm"
	ifaceSHMPool           = "wl_shm_pool"
	ifaceBuffer            = "wl_buffer"
	ifaceSeat              = "wl_seat"
	ifacePointer           = "wl_pointer"
	ifaceKeyboard          = "wl_keyboard"
	ifaceTouch             = "wl_touch"
	ifaceOutput            = "wl_output"
	ifaceSubcompositor     = "wl_subcompositor"
	ifaceSubsurface        = "wl_subsurface"
	ifaceDataDeviceManager = "wl_data_device_manager"
	ifaceDataSource        = "wl_data_source"
	ifaceDataDevice        = "wl_data_device"
	ifaceXDGWMBase         = "xdg_wm_base"
	ifaceXDGSurface        = "xdg_surface"
	ifaceXDGToplevel       = "xdg_toplevel"
	ifaceXDGPopup          = "xdg_popup"
	ifaceXDGPositioner     = "xdg_positioner"
)

// wl_display opcodes.
const (
	opDisplaySync        = 0 // sync(callback: new_id wl_callback)
	opDisplayGetRegistry = 1 // get_registry(registry: new_id wl_registry)
)
const (
	evDisplayError    = 0 // error(object_id, code, message)
	evDisplayDeleteID = 1 // delete_id(id)
)

// wl_registry opcodes.
const (
	opRegistryBind = 0 // bind(name, interface, version, id)
)
const (
	evRegistryGlobal       = 0 // global(name, interface, version)
	evRegistryGlobalRemove = 1 // global_remove(name)
)

// wl_callback opcodes.
const (
	evCallbackDone = 0 // done(serial)
)

// wl_compositor opcodes.
const (
	opCompositorCreateSurface = 0 // create_surface(id: new_id wl_surface)
	opCompositorCreateRegion  = 1 // create_region(id: new_id wl_region)
)

// wl_region opcodes.
const (
	opRegionDestroy  = 0
	opRegionAdd      = 1 // add(x, y, width, height)
	opRegionSubtract = 2 // subtract(x, y, width, height)
)

// wl_surface opcodes.
const (
	opSurfaceDestroy            = 0
	opSurfaceAttach             = 1 // attach(buffer, x, y)
	opSurfaceDamage             = 2 // damage(x, y, width, height)
	opSurfaceFrame              = 3 // frame(callback: new_id wl_callback)
	opSurfaceSetOpaqueRegion    = 4 // set_opaque_region(region)
	opSurfaceSetInputRegion     = 5 // set_input_region(region)
	opSurfaceCommit             = 6
	opSurfaceSetBufferTransform = 7 // set_buffer_transform(transform) [v2]
	opSurfaceSetBufferScale     = 8 // set_buffer_scale(scale) [v3]
	opSurfaceDamageBuffer       = 9 // damage_buffer(x, y, width, height) [v4]
)
const (
	evSurfaceEnter = 0 // enter(output)
	evSurfaceLeave = 1 // leave(output)
)

// wl_shm / wl_shm_pool / wl_buffer opcodes.
const (
	opSHMCreatePool       = 0 // create_pool(id, fd, size)
	opSHMPoolDestroy      = 0
	opSHMPoolCreateBuffer = 1 // create_buffer(id, offset, width, height, stride, format)
	opSHMPoolResize       = 2 // resize(size) [v2]
	opBufferDestroy       = 0
)
const (
	evSHMFormat     = 0 // format(format)
	evBufferRelease = 0 // release()
)

// wl_shm pixel formats. The numeric values deliberately match core.PixelFormat
// (FormatARGB8888 == 0, FormatXRGB8888 == 1), so conversion is a plain cast.
const (
	shmFormatARGB8888 = 0
	shmFormatXRGB8888 = 1
)

// xdg_wm_base / xdg_surface / xdg_toplevel / xdg_popup opcodes.
const (
	opWMBaseDestroy          = 0
	opWMBaseCreatePositioner = 1 // create_positioner(id: new_id xdg_positioner)
	opWMBaseGetXDGSurface    = 2 // get_xdg_surface(id, surface)
	opWMBasePong             = 3 // pong(serial)
)
const (
	evWMBasePing = 0 // ping(serial)
)

const (
	opXDGSurfaceDestroy           = 0
	opXDGSurfaceGetToplevel       = 1 // get_toplevel(id: new_id xdg_toplevel)
	opXDGSurfaceGetPopup          = 2 // get_popup(id, parent, positioner)
	opXDGSurfaceSetWindowGeometry = 3 // set_window_geometry(x, y, width, height)
	opXDGSurfaceAckConfigure      = 4 // ack_configure(serial)
)
const (
	evXDGSurfaceConfigure = 0 // configure(serial)
)

const (
	opToplevelDestroy         = 0
	opToplevelSetParent       = 1 // set_parent(parent)
	opToplevelSetTitle        = 2 // set_title(title)
	opToplevelSetAppID        = 3 // set_app_id(app_id)
	opToplevelShowWindowMenu  = 4 // show_window_menu(seat, serial, x, y)
	opToplevelMove            = 5 // move(seat, serial)
	opToplevelResize          = 6 // resize(seat, serial, edges)
	opToplevelSetMaxSize      = 7 // set_max_size(width, height)
	opToplevelSetMinSize      = 8 // set_min_size(width, height)
	opToplevelSetMaximized    = 9
	opToplevelUnsetMaximized  = 10
	opToplevelSetFullscreen   = 11 // set_fullscreen(output)
	opToplevelUnsetFullscreen = 12
	opToplevelSetMinimized    = 13
)
const (
	evToplevelConfigure       = 0 // configure(width, height, states: array)
	evToplevelClose           = 1 // close()
	evToplevelConfigureBounds = 2 // configure_bounds(width, height) [v2]
)

const (
	opPopupDestroy = 0
	opPopupGrab    = 1 // grab(seat, serial)
)
const (
	evPopupConfigure = 0 // configure(x, y, width, height)
	evPopupDone      = 1 // popup_done()
)

// xdg_positioner is a pure request-side helper; all its requests are inert.
const (
	opPositionerDestroy             = 0
	opPositionerSetSize             = 1
	opPositionerSetAnchorRect       = 2
	opPositionerSetAnchor           = 3
	opPositionerSetGravity          = 4
	opPositionerSetConstraintAdjust = 5
	opPositionerSetOffset           = 6
	opPositionerSetReactive         = 7
	opPositionerSetParentSize       = 8
	opPositionerSetParentConfigure  = 9
)

// wl_seat / wl_keyboard / wl_pointer / wl_touch opcodes.
const (
	opSeatGetPointer  = 0 // get_pointer(id: new_id wl_pointer)
	opSeatGetKeyboard = 1 // get_keyboard(id: new_id wl_keyboard)
	opSeatGetTouch    = 2 // get_touch(id: new_id wl_touch)
	opSeatRelease     = 3 // release() [v5]
)
const (
	evSeatCapabilities = 0 // capabilities(capabilities)
	evSeatName         = 1 // name(name) [v2]
)

// wl_seat capability bits.
const (
	seatCapPointer  = 1 << 0
	seatCapKeyboard = 1 << 1
	seatCapTouch    = 1 << 2
)

const (
	opKeyboardRelease = 0 // release() [v4]
)
const (
	evKeyboardKeymap     = 0 // keymap(format, fd, size)
	evKeyboardEnter      = 1 // enter(serial, surface, keys: array)
	evKeyboardLeave      = 2 // leave(serial, surface)
	evKeyboardKey        = 3 // key(serial, time, key, state)
	evKeyboardModifiers  = 4 // modifiers(serial, depressed, latched, locked, group)
	evKeyboardRepeatInfo = 5 // repeat_info(rate, delay) [v4]
)

const (
	opPointerSetCursor = 0 // set_cursor(serial, surface, hotspot_x, hotspot_y)
	opPointerRelease   = 1 // release() [v3]
)
const (
	evPointerEnter        = 0 // enter(serial, surface, surface_x, surface_y)
	evPointerLeave        = 1 // leave(serial, surface)
	evPointerMotion       = 2 // motion(time, surface_x, surface_y)
	evPointerButton       = 3 // button(serial, time, button, state)
	evPointerAxis         = 4 // axis(time, axis, value)
	evPointerFrame        = 5 // frame() [v5]
	evPointerAxisSource   = 6 // axis_source(axis_source) [v5]
	evPointerAxisStop     = 7 // axis_stop(time, axis) [v5]
	evPointerAxisDiscrete = 8 // axis_discrete(axis, discrete) [v5]
)

// wl_pointer axis identifiers.
const (
	axisVertical   = 0
	axisHorizontal = 1
)

const (
	opTouchRelease = 0
)
const (
	evTouchDown        = 0
	evTouchUp          = 1
	evTouchMotion      = 2
	evTouchFrame       = 3
	evTouchCancel      = 4
	evTouchShape       = 5
	evTouchOrientation = 6
)

// wl_output opcodes.
const (
	opOutputRelease = 0 // release() [v3]
)
const (
	evOutputGeometry    = 0 // geometry(x, y, phys_w, phys_h, subpixel, make, model, transform)
	evOutputMode        = 1 // mode(flags, width, height, refresh)
	evOutputDone        = 2 // done()
	evOutputScale       = 3 // scale(factor) [v2]
	evOutputName        = 4 // name(name) [v4]
	evOutputDescription = 5 // description(description) [v4]
)

// wl_subcompositor / wl_subsurface opcodes.
const (
	opSubDestroy       = 0
	opSubGetSubsurface = 1 // get_subsurface(id, surface, parent)
)
const (
	opSubsurfaceDestroy     = 0
	opSubsurfaceSetPosition = 1 // set_position(x, y)
	opSubsurfacePlaceAbove  = 2 // place_above(sibling)
	opSubsurfacePlaceBelow  = 3 // place_below(sibling)
	opSubsurfaceSetSync     = 4 // set_sync()
	opSubsurfaceSetDesync   = 5 // set_desync()
)

// wl_data_device_manager / wl_data_source / wl_data_device opcodes.
const (
	opDDMCreateDataSource = 0 // create_data_source(id: new_id wl_data_source)
	opDDMGetDataDevice    = 1 // get_data_device(id, seat)
)
const (
	opDataSourceOffer      = 0 // offer(mime_type)
	opDataSourceDestroy    = 1
	opDataSourceSetActions = 2 // set_actions(actions) [v3]
)
const (
	opDataDeviceStartDrag    = 0 // start_drag(source, origin, icon, seat, serial)
	opDataDeviceSetSelection = 1 // set_selection(source, serial)
	opDataDeviceRelease      = 2 // release() [v2]
)
const (
	evDataDeviceDataOffer = 0 // data_offer(id: new_id wl_data_offer)
	evDataDeviceSelection = 1 // selection(source)
	evDataDeviceMotion    = 2 // motion(time, x, y)
	evDataDeviceDrop      = 3 // drop()
	evDataDeviceLeave     = 4 // leave()
)

// wl_display protocol error codes.
const (
	protoErrInvalidObject   = 1
	protoErrInvalidMethod   = 2
	protoErrInvalidArgument = 3
	protoErrNoMemory        = 4
	protoErrImplementation  = 5
)

// opSpec describes one request or event: its symbolic name and wire
// signature. Signature letters are defined in wire.go.
type opSpec struct {
	name string
	sig  string
}

// ifaceSpec is the complete request/event table for one interface.
type ifaceSpec struct {
	name     string
	version  uint32
	requests []opSpec // indexed by request opcode
	events   []opSpec // indexed by event opcode
}

// ifaceSpecs maps interface name to its opcode and signature table. The
// dispatcher and the logger both read from here, so they can never drift.
var ifaceSpecs = map[string]*ifaceSpec{
	ifaceDisplay: {
		name: ifaceDisplay, version: 1,
		requests: []opSpec{
			{name: "sync", sig: "n"},
			{name: "get_registry", sig: "n"},
		},
		events: []opSpec{
			{name: "error", sig: "usu"},
			{name: "delete_id", sig: "u"},
		},
	},
	ifaceRegistry: {
		name: ifaceRegistry, version: 1,
		requests: []opSpec{
			{name: "bind", sig: "usun"},
		},
		events: []opSpec{
			{name: "global", sig: "usu"},
			{name: "global_remove", sig: "u"},
		},
	},
	ifaceCallback: {
		name: ifaceCallback, version: 1,
		events: []opSpec{{name: "done", sig: "u"}},
	},
	ifaceCompositor: {
		name: ifaceCompositor, version: 4,
		requests: []opSpec{
			{name: "create_surface", sig: "n"},
			{name: "create_region", sig: "n"},
		},
	},
	ifaceRegion: {
		name: ifaceRegion, version: 1,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "add", sig: "iiii"},
			{name: "subtract", sig: "iiii"},
		},
	},
	ifaceSurface: {
		name: ifaceSurface, version: 4,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "attach", sig: "oii"},
			{name: "damage", sig: "iiii"},
			{name: "frame", sig: "n"},
			{name: "set_opaque_region", sig: "o"},
			{name: "set_input_region", sig: "o"},
			{name: "commit", sig: ""},
			{name: "set_buffer_transform", sig: "i"},
			{name: "set_buffer_scale", sig: "i"},
			{name: "damage_buffer", sig: "iiii"},
		},
		events: []opSpec{
			{name: "enter", sig: "o"},
			{name: "leave", sig: "o"},
		},
	},
	ifaceSHM: {
		name: ifaceSHM, version: 1,
		requests: []opSpec{
			{name: "create_pool", sig: "nhi"},
		},
		events: []opSpec{
			{name: "format", sig: "u"},
		},
	},
	ifaceSHMPool: {
		name: ifaceSHMPool, version: 2,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "create_buffer", sig: "niiiiu"},
			{name: "resize", sig: "i"},
		},
	},
	ifaceBuffer: {
		name: ifaceBuffer, version: 1,
		requests: []opSpec{
			{name: "destroy", sig: ""},
		},
		events: []opSpec{
			{name: "release", sig: ""},
		},
	},
	ifaceSeat: {
		name: ifaceSeat, version: 5,
		requests: []opSpec{
			{name: "get_pointer", sig: "n"},
			{name: "get_keyboard", sig: "n"},
			{name: "get_touch", sig: "n"},
			{name: "release", sig: ""},
		},
		events: []opSpec{
			{name: "capabilities", sig: "u"},
			{name: "name", sig: "s"},
		},
	},
	ifacePointer: {
		name: ifacePointer, version: 5,
		requests: []opSpec{
			{name: "set_cursor", sig: "uoii"},
			{name: "release", sig: ""},
		},
		events: []opSpec{
			{name: "enter", sig: "uoff"},
			{name: "leave", sig: "uo"},
			{name: "motion", sig: "uff"},
			{name: "button", sig: "uuuu"},
			{name: "axis", sig: "uuf"},
			{name: "frame", sig: ""},
			{name: "axis_source", sig: "u"},
			{name: "axis_stop", sig: "uu"},
			{name: "axis_discrete", sig: "ui"},
		},
	},
	ifaceKeyboard: {
		name: ifaceKeyboard, version: 4,
		requests: []opSpec{
			{name: "release", sig: ""},
		},
		events: []opSpec{
			{name: "keymap", sig: "uhu"},
			{name: "enter", sig: "uooa"},
			{name: "leave", sig: "uo"},
			{name: "key", sig: "uuuu"},
			{name: "modifiers", sig: "uuuuu"},
			{name: "repeat_info", sig: "uu"},
		},
	},
	ifaceTouch: {
		name: ifaceTouch, version: 1,
		requests: []opSpec{
			{name: "release", sig: ""},
		},
		events: []opSpec{
			{name: "down", sig: "uuoff"},
			{name: "up", sig: "uu"},
			{name: "motion", sig: "uiff"},
			{name: "frame", sig: ""},
			{name: "cancel", sig: ""},
			{name: "shape", sig: "uuff"},
			{name: "orientation", sig: "uuf"},
		},
	},
	ifaceOutput: {
		name: ifaceOutput, version: 3,
		requests: []opSpec{
			{name: "release", sig: ""},
		},
		events: []opSpec{
			{name: "geometry", sig: "iiiiissi"},
			{name: "mode", sig: "uiii"},
			{name: "done", sig: ""},
			{name: "scale", sig: "i"},
			{name: "name", sig: "s"},
			{name: "description", sig: "s"},
		},
	},
	ifaceSubcompositor: {
		name: ifaceSubcompositor, version: 1,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "get_subsurface", sig: "noo"},
		},
	},
	ifaceSubsurface: {
		name: ifaceSubsurface, version: 1,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "set_position", sig: "ii"},
			{name: "place_above", sig: "o"},
			{name: "place_below", sig: "o"},
			{name: "set_sync", sig: ""},
			{name: "set_desync", sig: ""},
		},
	},
	ifaceDataDeviceManager: {
		name: ifaceDataDeviceManager, version: 3,
		requests: []opSpec{
			{name: "create_data_source", sig: "n"},
			{name: "get_data_device", sig: "no"},
		},
	},
	ifaceDataSource: {
		name: ifaceDataSource, version: 3,
		requests: []opSpec{
			{name: "offer", sig: "s"},
			{name: "destroy", sig: ""},
			{name: "set_actions", sig: "u"},
		},
	},
	ifaceDataDevice: {
		name: ifaceDataDevice, version: 2,
		requests: []opSpec{
			{name: "start_drag", sig: "oooou"},
			{name: "set_selection", sig: "ou"},
			{name: "release", sig: ""},
		},
		events: []opSpec{
			{name: "data_offer", sig: "n"},
			{name: "selection", sig: "o"},
			{name: "motion", sig: "uff"},
			{name: "drop", sig: ""},
			{name: "leave", sig: ""},
		},
	},
	ifaceXDGWMBase: {
		name: ifaceXDGWMBase, version: 3,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "create_positioner", sig: "n"},
			{name: "get_xdg_surface", sig: "no"},
			{name: "pong", sig: "u"},
		},
		events: []opSpec{
			{name: "ping", sig: "u"},
		},
	},
	ifaceXDGPositioner: {
		name: ifaceXDGPositioner, version: 3,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "set_size", sig: "ii"},
			{name: "set_anchor_rect", sig: "iiii"},
			{name: "set_anchor", sig: "u"},
			{name: "set_gravity", sig: "u"},
			{name: "set_constraint_adjustment", sig: "u"},
			{name: "set_offset", sig: "ii"},
			{name: "set_reactive", sig: ""},
			{name: "set_parent_size", sig: "ii"},
			{name: "set_parent_configure", sig: "u"},
		},
	},
	ifaceXDGSurface: {
		name: ifaceXDGSurface, version: 3,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "get_toplevel", sig: "n"},
			{name: "get_popup", sig: "noo"},
			{name: "set_window_geometry", sig: "iiii"},
			{name: "ack_configure", sig: "u"},
		},
		events: []opSpec{
			{name: "configure", sig: "u"},
		},
	},
	ifaceXDGToplevel: {
		name: ifaceXDGToplevel, version: 3,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "set_parent", sig: "o"},
			{name: "set_title", sig: "s"},
			{name: "set_app_id", sig: "s"},
			{name: "show_window_menu", sig: "ouii"},
			{name: "move", sig: "ou"},
			{name: "resize", sig: "ouu"},
			{name: "set_max_size", sig: "ii"},
			{name: "set_min_size", sig: "ii"},
			{name: "set_maximized", sig: ""},
			{name: "unset_maximized", sig: ""},
			{name: "set_fullscreen", sig: "o"},
			{name: "unset_fullscreen", sig: ""},
			{name: "set_minimized", sig: ""},
		},
		events: []opSpec{
			{name: "configure", sig: "iia"},
			{name: "close", sig: ""},
			{name: "configure_bounds", sig: "ii"},
		},
	},
	ifaceXDGPopup: {
		name: ifaceXDGPopup, version: 3,
		requests: []opSpec{
			{name: "destroy", sig: ""},
			{name: "grab", sig: "ou"},
		},
		events: []opSpec{
			{name: "configure", sig: "iiii"},
			{name: "popup_done", sig: ""},
		},
	},
}

// opSignature returns the signature of a request, or "" when the opcode is
// out of range. An empty signature is also valid for a no-argument request;
// callers must check the opcode separately to distinguish the two.
func opSignature(iface string, opcode uint16) (string, bool) {
	spec := ifaceSpecs[iface]
	if spec == nil || int(opcode) >= len(spec.requests) {
		return "", false
	}
	return spec.requests[opcode].sig, true
}

// eventSignature returns the signature of an event by opcode.
func eventSignature(iface string, opcode uint16) (string, bool) {
	spec := ifaceSpecs[iface]
	if spec == nil || int(opcode) >= len(spec.events) {
		return "", false
	}
	return spec.events[opcode].sig, true
}

// global is one advertised wl_registry global.
type global struct {
	name    uint32
	iface   string
	version uint32
}

// globals is the fixed set of globals exposed to every client. Names are
// stable for the lifetime of the server.
var globals = []global{
	{name: 1, iface: ifaceCompositor, version: 4},
	{name: 2, iface: ifaceSHM, version: 1},
	{name: 3, iface: ifaceXDGWMBase, version: 3},
	{name: 4, iface: ifaceSeat, version: 5},
	{name: 5, iface: ifaceOutput, version: 3},
	{name: 6, iface: ifaceDataDeviceManager, version: 3},
	{name: 7, iface: ifaceSubcompositor, version: 1},
}

// globalByName looks up a registered global.
func globalByName(name uint32) *global {
	for i := range globals {
		if globals[i].name == name {
			return &globals[i]
		}
	}
	return nil
}

// createdObject identifies the new_id argument of a request and the interface
// of the object it creates. The reader uses this to register placeholders
// before the render loop handles the request, which is necessary because
// several requests may be packed into a single socket read.
type createdObject struct {
	arg   int
	iface string
}

var createdByRequest = map[string]map[uint16]createdObject{
	ifaceDisplay: {
		opDisplaySync:        {arg: 0, iface: ifaceCallback},
		opDisplayGetRegistry: {arg: 0, iface: ifaceRegistry},
	},
	ifaceCompositor: {
		opCompositorCreateSurface: {arg: 0, iface: ifaceSurface},
		opCompositorCreateRegion:  {arg: 0, iface: ifaceRegion},
	},
	ifaceSHM: {
		opSHMCreatePool: {arg: 0, iface: ifaceSHMPool},
	},
	ifaceSHMPool: {
		opSHMPoolCreateBuffer: {arg: 0, iface: ifaceBuffer},
	},
	ifaceSurface: {
		opSurfaceFrame: {arg: 0, iface: ifaceCallback},
	},
	ifaceXDGWMBase: {
		opWMBaseCreatePositioner: {arg: 0, iface: ifaceXDGPositioner},
		opWMBaseGetXDGSurface:    {arg: 0, iface: ifaceXDGSurface},
	},
	ifaceXDGSurface: {
		opXDGSurfaceGetToplevel: {arg: 0, iface: ifaceXDGToplevel},
		opXDGSurfaceGetPopup:    {arg: 0, iface: ifaceXDGPopup},
	},
	ifaceSeat: {
		opSeatGetPointer:  {arg: 0, iface: ifacePointer},
		opSeatGetKeyboard: {arg: 0, iface: ifaceKeyboard},
		opSeatGetTouch:    {arg: 0, iface: ifaceTouch},
	},
	ifaceSubcompositor: {
		opSubGetSubsurface: {arg: 0, iface: ifaceSubsurface},
	},
	ifaceDataDeviceManager: {
		opDDMCreateDataSource: {arg: 0, iface: ifaceDataSource},
		opDDMGetDataDevice:    {arg: 0, iface: ifaceDataDevice},
	},
}

// createdBy looks up the object a request creates, if any.
func createdBy(iface string, opcode uint16) (createdObject, bool) {
	m := createdByRequest[iface]
	if m == nil {
		return createdObject{}, false
	}
	c, ok := m[opcode]
	return c, ok
}
