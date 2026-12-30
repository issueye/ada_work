package tsx

import (
	"fmt"
	"strings"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type elemKind uint16

const (
	elemInvalid elemKind = iota
	elemColumn
	elemRow
	elemBox
	elemCanvas
	elemZStack
	elemScrollView
	elemSpacer
	elemDivider
	elemText
	elemButton
	elemPrimaryButton
	elemBadge
	elemLink
	elemSpinner
	elemProgressBar
	elemMeter
	elemAvatar
	elemTextInput
	elemSearchField
	elemNumberInput
	elemEditableText
	elemCheckbox
	elemSwitch
	elemToggle
	elemRadio
	elemRadioGroup
	elemSlider
	elemStepSlider
	elemStepper
	elemRating
	elemSelect
	elemSegmented
	elemTabs
	elemTabPanels
	elemAccordion
	elemAccordionItem
	elemCollapsible
	elemDialog
	elemOverlay
	elemSidebar
	elemSidebarSection
	elemSidebarItem
	elemToolbar
	elemForm
	elemField
	elemFieldset
	elemShow
	elemFor
	elemList
	elemDynamic
	elemFragment
	// Plugin author surface (batch 3): elements the ada_t template
	// vocabulary had and mygo/ui was missing.
	elemIcon
	elemImage
	elemMarkdown
	elemAlertDialog
	elemPopover
	elemModal
	elemSplit
)

var intrinsicTags = map[string]elemKind{
	"column":         elemColumn,
	"col":            elemColumn,
	"row":            elemRow,
	"box":            elemBox,
	"div":            elemBox,
	"view":           elemBox,
	"canvas":         elemCanvas,
	"zstack":         elemZStack,
	"scrollview":     elemScrollView,
	"scroll":         elemScrollView,
	"spacer":         elemSpacer,
	"divider":        elemDivider,
	"hr":             elemDivider,
	"text":           elemText,
	"span":           elemText,
	"p":              elemText,
	"button":         elemButton,
	"primarybutton":  elemPrimaryButton,
	"badge":          elemBadge,
	"link":           elemLink,
	"a":              elemLink,
	"spinner":        elemSpinner,
	"progressbar":    elemProgressBar,
	"progress":       elemProgressBar,
	"meter":          elemMeter,
	"avatar":         elemAvatar,
	"textinput":      elemTextInput,
	"input":          elemTextInput,
	"searchfield":    elemSearchField,
	"numberinput":    elemNumberInput,
	"editabletext":   elemEditableText,
	"checkbox":       elemCheckbox,
	"switch":         elemSwitch,
	"toggle":         elemToggle,
	"radio":          elemRadio,
	"radiogroup":     elemRadioGroup,
	"slider":         elemSlider,
	"stepslider":     elemStepSlider,
	"stepper":        elemStepper,
	"rating":         elemRating,
	"select":         elemSelect,
	"segmented":      elemSegmented,
	"tabs":           elemTabs,
	"tabpanels":      elemTabPanels,
	"accordion":      elemAccordion,
	"accordionitem":  elemAccordionItem,
	"collapsible":    elemCollapsible,
	"dialog":         elemDialog,
	"overlay":        elemOverlay,
	"sidebar":        elemSidebar,
	"sidebarsection": elemSidebarSection,
	"sidebaritem":    elemSidebarItem,
	"toolbar":        elemToolbar,
	"form":           elemForm,
	"field":          elemField,
	"fieldset":       elemFieldset,
	"show":           elemShow,
	"for":            elemFor,
	"list":           elemList,
	"dynamic":        elemDynamic,
	"fragment":       elemFragment,
	"icon":           elemIcon,
	"image":          elemImage,
	"markdown":       elemMarkdown,
	"alertdialog":    elemAlertDialog,
	"popover":        elemPopover,
	"modal":          elemModal,
	"split":          elemSplit,
}

var uiComponentExports = []struct {
	name string
	kind elemKind
}{
	{"Column", elemColumn},
	{"Row", elemRow},
	{"Box", elemBox},
	{"Canvas", elemCanvas},
	{"ZStack", elemZStack},
	{"ScrollView", elemScrollView},
	{"Spacer", elemSpacer},
	{"Divider", elemDivider},
	{"Text", elemText},
	{"Button", elemButton},
	{"PrimaryButton", elemPrimaryButton},
	{"Badge", elemBadge},
	{"Link", elemLink},
	{"Spinner", elemSpinner},
	{"ProgressBar", elemProgressBar},
	{"Meter", elemMeter},
	{"Avatar", elemAvatar},
	{"TextInput", elemTextInput},
	{"SearchField", elemSearchField},
	{"NumberInput", elemNumberInput},
	{"EditableText", elemEditableText},
	{"Checkbox", elemCheckbox},
	{"Switch", elemSwitch},
	{"Toggle", elemToggle},
	{"Radio", elemRadio},
	{"RadioGroup", elemRadioGroup},
	{"Slider", elemSlider},
	{"StepSlider", elemStepSlider},
	{"Stepper", elemStepper},
	{"Rating", elemRating},
	{"Select", elemSelect},
	{"Segmented", elemSegmented},
	{"Tabs", elemTabs},
	{"TabPanels", elemTabPanels},
	{"Accordion", elemAccordion},
	{"AccordionItem", elemAccordionItem},
	{"Collapsible", elemCollapsible},
	{"Dialog", elemDialog},
	{"Overlay", elemOverlay},
	{"Sidebar", elemSidebar},
	{"SidebarSection", elemSidebarSection},
	{"SidebarItem", elemSidebarItem},
	{"Toolbar", elemToolbar},
	{"Form", elemForm},
	{"Field", elemField},
	{"Fieldset", elemFieldset},
	{"Show", elemShow},
	{"For", elemFor},
	{"List", elemList},
	{"Dynamic", elemDynamic},
	{"Fragment", elemFragment},
	{"Icon", elemIcon},
	{"Image", elemImage},
	{"Markdown", elemMarkdown},
	{"AlertDialog", elemAlertDialog},
	{"Popover", elemPopover},
	{"Modal", elemModal},
	{"Split", elemSplit},
}

// propKeys caches interned PropertyKeys once per session so every prop lookup
// is O(1) with zero string allocation.
type propKeys struct {
	style              engine.PropertyKey
	class              engine.PropertyKey
	className          engine.PropertyKey
	disabled           engine.PropertyKey
	label              engine.PropertyKey
	key                engine.PropertyKey
	tooltip            engine.PropertyKey
	focusable          engine.PropertyKey
	autoFocus          engine.PropertyKey
	selectable         engine.PropertyKey
	readOnly           engine.PropertyKey
	passThrough        engine.PropertyKey
	checked            engine.PropertyKey
	selected           engine.PropertyKey
	ref                engine.PropertyKey
	children           engine.PropertyKey
	onClick            engine.PropertyKey
	onHover            engine.PropertyKey
	onPress            engine.PropertyKey
	onPointer          engine.PropertyKey
	onPointerMove      engine.PropertyKey
	onKey              engine.PropertyKey
	onKeyUp            engine.PropertyKey
	onFocus            engine.PropertyKey
	onFocusLeave       engine.PropertyKey
	onScroll           engine.PropertyKey
	onChange           engine.PropertyKey
	onSubmit           engine.PropertyKey
	onActivate         engine.PropertyKey
	onDraw             engine.PropertyKey
	x                  engine.PropertyKey
	y                  engine.PropertyKey
	width              engine.PropertyKey
	height             engine.PropertyKey
	placeholder        engine.PropertyKey
	password           engine.PropertyKey
	multiline          engine.PropertyKey
	maxLength          engine.PropertyKey
	value              engine.PropertyKey
	on                 engine.PropertyKey
	open               engine.PropertyKey
	min                engine.PropertyKey
	max                engine.PropertyKey
	step               engine.PropertyKey
	options            engine.PropertyKey
	labels             engine.PropertyKey
	when               engine.PropertyKey
	fallback           engine.PropertyKey
	each               engine.PropertyKey
	rowHeight          engine.PropertyKey
	estimatedRowHeight engine.PropertyKey
	overscan           engine.PropertyKey
	url                engine.PropertyKey
	href               engine.PropertyKey
	title              engine.PropertyKey
	legend             engine.PropertyKey
	name               engine.PropertyKey
	id                 engine.PropertyKey
	fillEqually        engine.PropertyKey
	scrollbars         engine.PropertyKey
	index              engine.PropertyKey
	src                engine.PropertyKey
	fit                engine.PropertyKey
	buttons            engine.PropertyKey
	message            engine.PropertyKey
	onAction           engine.PropertyKey
	placement          engine.PropertyKey
	followEnd          engine.PropertyKey
	scrollKey          engine.PropertyKey
	text               engine.PropertyKey
	vertical           engine.PropertyKey
	size               engine.PropertyKey
	dragWindow         engine.PropertyKey
	role               engine.PropertyKey
	expanded           engine.PropertyKey
	focusGroup         engine.PropertyKey
}

func (k *propKeys) init(r *engine.Realm) {
	k.style = r.KeyFromGoString("style")
	k.class = r.KeyFromGoString("class")
	k.className = r.KeyFromGoString("className")
	k.disabled = r.KeyFromGoString("disabled")
	k.label = r.KeyFromGoString("label")
	k.key = r.KeyFromGoString("key")
	k.tooltip = r.KeyFromGoString("tooltip")
	k.focusable = r.KeyFromGoString("focusable")
	k.autoFocus = r.KeyFromGoString("autoFocus")
	k.selectable = r.KeyFromGoString("selectable")
	k.readOnly = r.KeyFromGoString("readOnly")
	k.passThrough = r.KeyFromGoString("passThrough")
	k.checked = r.KeyFromGoString("checked")
	k.selected = r.KeyFromGoString("selected")
	k.ref = r.KeyFromGoString("ref")
	k.children = r.KeyFromGoString("children")
	k.onClick = r.KeyFromGoString("onClick")
	k.onHover = r.KeyFromGoString("onHover")
	k.onPress = r.KeyFromGoString("onPress")
	k.onPointer = r.KeyFromGoString("onPointer")
	k.onPointerMove = r.KeyFromGoString("onPointerMove")
	k.onKey = r.KeyFromGoString("onKey")
	k.onKeyUp = r.KeyFromGoString("onKeyUp")
	k.onFocus = r.KeyFromGoString("onFocus")
	k.onFocusLeave = r.KeyFromGoString("onFocusLeave")
	k.onScroll = r.KeyFromGoString("onScroll")
	k.onChange = r.KeyFromGoString("onChange")
	k.onSubmit = r.KeyFromGoString("onSubmit")
	k.onActivate = r.KeyFromGoString("onActivate")
	k.onDraw = r.KeyFromGoString("onDraw")
	k.x = r.KeyFromGoString("x")
	k.y = r.KeyFromGoString("y")
	k.width = r.KeyFromGoString("width")
	k.height = r.KeyFromGoString("height")
	k.placeholder = r.KeyFromGoString("placeholder")
	k.password = r.KeyFromGoString("password")
	k.multiline = r.KeyFromGoString("multiline")
	k.maxLength = r.KeyFromGoString("maxLength")
	k.value = r.KeyFromGoString("value")
	k.on = r.KeyFromGoString("on")
	k.open = r.KeyFromGoString("open")
	k.min = r.KeyFromGoString("min")
	k.max = r.KeyFromGoString("max")
	k.step = r.KeyFromGoString("step")
	k.options = r.KeyFromGoString("options")
	k.labels = r.KeyFromGoString("labels")
	k.when = r.KeyFromGoString("when")
	k.fallback = r.KeyFromGoString("fallback")
	k.each = r.KeyFromGoString("each")
	k.rowHeight = r.KeyFromGoString("rowHeight")
	k.estimatedRowHeight = r.KeyFromGoString("estimatedRowHeight")
	k.overscan = r.KeyFromGoString("overscan")
	k.url = r.KeyFromGoString("url")
	k.href = r.KeyFromGoString("href")
	k.title = r.KeyFromGoString("title")
	k.legend = r.KeyFromGoString("legend")
	k.name = r.KeyFromGoString("name")
	k.id = r.KeyFromGoString("id")
	k.fillEqually = r.KeyFromGoString("fillEqually")
	k.scrollbars = r.KeyFromGoString("scrollbars")
	k.index = r.KeyFromGoString("index")
	k.src = r.KeyFromGoString("src")
	k.fit = r.KeyFromGoString("fit")
	k.buttons = r.KeyFromGoString("buttons")
	k.message = r.KeyFromGoString("message")
	k.onAction = r.KeyFromGoString("onAction")
	k.placement = r.KeyFromGoString("placement")
	k.followEnd = r.KeyFromGoString("followEnd")
	k.scrollKey = r.KeyFromGoString("scrollKey")
	k.text = r.KeyFromGoString("text")
	k.vertical = r.KeyFromGoString("vertical")
	k.size = r.KeyFromGoString("size")
	k.dragWindow = r.KeyFromGoString("dragWindow")
	k.role = r.KeyFromGoString("role")
	k.expanded = r.KeyFromGoString("expanded")
	k.focusGroup = r.KeyFromGoString("focusGroup")
}

func uiExportNames() []string {
	names := make([]string, 0, len(uiComponentExports)+16)
	for _, c := range uiComponentExports {
		names = append(names, c.name)
	}
	names = append(names,
		"createSignal", "createMemo", "createEffect",
		"reactive", "computed", "watch", "onMount", "onUnmount",
		"batch", "untrack", "onCleanup", "flush",
		"createStyle", "cx", "createPath", "onShortcut",
		"toast", "toastAction", "openURL", "clipboard",
		"useTheme", "setTheme", "announce",
	)
	return names
}

func appExportNames() []string {
	return []string{
		"onShortcut", "toast", "toastAction", "openURL", "clipboard", "useTheme", "setTheme", "announce",
	}
}

func (s *session) installUIModule() {
	r := s.r
	obj := r.NewObjectCap(len(uiComponentExports) + 24)

	for _, c := range uiComponentExports {
		sentinel := r.NewObject()
		sentinel.SetInternal(c.kind)
		obj.DefineOwnDataFast(r, r.KeyFromGoString(c.name), engine.ObjectValue(sentinel), attrDefault)
	}

	def := func(name string, length int, fn engine.NativeFunc) {
		obj.DefineOwnDataFast(r, r.KeyFromGoString(name), engine.ObjectValue(
			r.NewNativeFunction(r.InternGoString(name), length, fn),
		), attrDefault)
	}

	def("createSignal", 1, s.jsCreateSignal)
	def("reactive", 1, s.jsReactive)
	def("computed", 1, s.jsCreateMemo)
	def("watch", 2, s.jsWatch)
	def("onMount", 1, s.jsOnMount)
	def("onUnmount", 1, s.jsOnCleanup)
	def("createMemo", 1, s.jsCreateMemo)
	def("createEffect", 1, s.jsCreateEffect)
	def("batch", 1, s.jsBatch)
	def("untrack", 1, s.jsUntrack)
	def("onCleanup", 1, s.jsOnCleanup)
	def("flush", 0, s.jsFlush)
	def("createStyle", 1, s.jsCreateStyle)
	def("cx", 1, s.jsCx)
	def("createPath", 0, s.jsCreatePath)
	caps := s.app.opts.Security.Capabilities
	def("onShortcut", 2, s.capFunc("onShortcut", caps.Shortcut, s.jsOnShortcut))
	def("toast", 1, s.capFunc("toast", caps.Toast, s.jsToast))
	def("toastAction", 3, s.capFunc("toastAction", caps.Toast, s.jsToastAction))
	def("openURL", 1, s.capFunc("openURL", caps.OpenURL, s.jsOpenURL))
	def("useTheme", 0, s.jsUseTheme)
	def("setTheme", 1, s.capFunc("setTheme", caps.Theme, s.jsSetTheme))
	def("announce", 1, s.capFunc("announce", caps.Announce, s.jsAnnounce))

	clip := s.makeClipboardObj()
	obj.DefineOwnDataFast(r, r.KeyFromGoString("clipboard"), engine.ObjectValue(clip), attrDefault)

	r.Global.DefineOwnDataFast(r, r.KeyFromGoString("__mygo_ui"), engine.ObjectValue(obj), attrHidden)
}

func (s *session) installAppModule() {
	r := s.r
	obj := r.NewObjectCap(8)
	def := func(name string, length int, fn engine.NativeFunc) {
		obj.DefineOwnDataFast(r, r.KeyFromGoString(name), engine.ObjectValue(
			r.NewNativeFunction(r.InternGoString(name), length, fn),
		), attrDefault)
	}
	caps := s.app.opts.Security.Capabilities
	def("onShortcut", 2, s.capFunc("onShortcut", caps.Shortcut, s.jsOnShortcut))
	def("toast", 1, s.capFunc("toast", caps.Toast, s.jsToast))
	def("toastAction", 3, s.capFunc("toastAction", caps.Toast, s.jsToastAction))
	def("openURL", 1, s.capFunc("openURL", caps.OpenURL, s.jsOpenURL))
	def("useTheme", 0, s.jsUseTheme)
	def("setTheme", 1, s.capFunc("setTheme", caps.Theme, s.jsSetTheme))
	def("announce", 1, s.capFunc("announce", caps.Announce, s.jsAnnounce))
	obj.DefineOwnDataFast(r, r.KeyFromGoString("clipboard"), engine.ObjectValue(s.makeClipboardObj()), attrDefault)

	r.Global.DefineOwnDataFast(r, r.KeyFromGoString("__mygo_app"), engine.ObjectValue(obj), attrHidden)
}

func (s *session) makeClipboardObj() *engine.Object {
	r := s.r
	clip := r.NewObjectCap(2)
	granted := s.app.opts.Security.Capabilities.Clipboard
	clip.DefineOwnDataFast(r, r.KeyFromGoString("read"), engine.ObjectValue(
		r.NewNativeFunction(r.InternGoString("read"), 0, s.capFunc("clipboard.read", granted, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
			if c := s.uiCtx; c != nil {
				return jsString(c.Clipboard().Text()), nil
			}
			return jsString(""), nil
		})),
	), attrDefault)
	clip.DefineOwnDataFast(r, r.KeyFromGoString("write"), engine.ObjectValue(
		r.NewNativeFunction(r.InternGoString("write"), 1, s.capFunc("clipboard.write", granted, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			if c := s.uiCtx; c != nil {
				c.WriteClipboard(valueToString(r, engine.Arg(args, 0)))
			}
			return engine.Undefined(), nil
		})),
	), attrDefault)
	return clip
}

// --- Core __mount(tag, props, children) dispatcher ---

func (s *session) jsMount(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	release, err := s.acquireNode()
	if err != nil {
		return engine.Undefined(), err
	}
	if s.uiCtx != nil {
		ui.OnCleanup(release)
	}
	tag := engine.Arg(args, 0)
	propsVal := engine.Arg(args, 1)
	childrenVal := engine.Arg(args, 2)

	// 1. Built-in native UI sentinel object (fastest path: 1 pointer deref!)
	if tag.IsObject() {
		o := tag.AsObject()
		if kind, ok := o.Internal().(elemKind); ok {
			return s.mountElement(kind, propsVal, childrenVal)
		}
		if comp, ok := o.Internal().(*boundComponent); ok {
			return s.mountGoComponent(comp, propsVal, childrenVal)
		}
		// 2. User-defined function component
		if engine.IsCallable(tag) {
			return s.mountComponent(o, propsVal, childrenVal)
		}
	}

	// 3. Lowercase intrinsic tag string (e.g. "column", "text", "button")
	if tag.IsString() {
		name := strings.ToLower(valueToString(r, tag))
		if kind, ok := intrinsicTags[name]; ok {
			return s.mountElement(kind, propsVal, childrenVal)
		}
		return engine.Undefined(), fmt.Errorf("tsx: unknown intrinsic element <%s>", name)
	}

	return engine.Undefined(), fmt.Errorf("tsx: invalid JSX tag type %v", tag.Type())
}

func (s *session) mountComponent(fn *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	r := s.r
	var propsObj *engine.Object
	if propsVal.IsObject() {
		propsObj = propsVal.AsObject()
	} else {
		propsObj = r.NewObject()
	}
	if !childrenVal.IsUndefined() {
		// Wrap mount callback as a lazy __jsx thunk so {props.children} inside
		// the component mounts into whatever container the component chooses.
		cv := childrenVal
		if engine.IsCallable(cv) {
			jSig, gSig := extractJSSignal(cv)
			if jSig == nil && gSig == nil && extractJSMemo(cv) == nil {
				o := r.NewObject()
				o.SetInternal(&jsxThunk{fn: cv.AsObject()})
				cv = engine.ObjectValue(o)
			}
		}
		propsObj.DefineOwnDataFast(r, s.keys.children, cv, attrDefault)
	}
	res, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.ObjectValue(propsObj)})
	if err != nil {
		return engine.Undefined(), err
	}
	if err := s.mountValue(res); err != nil {
		return engine.Undefined(), err
	}
	return engine.Undefined(), nil
}

func (s *session) mountElement(kind elemKind, propsVal, childrenVal engine.Value) (engine.Value, error) {
	var props *engine.Object
	if propsVal.IsObject() {
		props = propsVal.AsObject()
	}

	switch kind {
	case elemFragment:
		return engine.Undefined(), s.mountChildrenCallback(childrenVal)

	case elemColumn:
		el := ui.Column()
		s.applyCommonProps(el, props, propsVal)
		s.mountElementChildren(el, childrenVal)
		return s.wrapElement(el), nil

	case elemRow:
		el := ui.Row()
		s.applyCommonProps(el, props, propsVal)
		s.mountElementChildren(el, childrenVal)
		return s.wrapElement(el), nil

	case elemBox, elemCanvas:
		el := ui.Box()
		s.applyCommonProps(el, props, propsVal)
		s.mountElementChildren(el, childrenVal)
		return s.wrapElement(el), nil

	case elemZStack:
		el := ui.ZStack()
		s.applyCommonProps(el, props, propsVal)
		s.mountElementChildren(el, childrenVal)
		return s.wrapElement(el), nil

	case elemScrollView:
		el := ui.ScrollView()
		if props != nil {
			if v, ok := s.getStaticBool(props, s.keys.scrollbars); ok {
				el.Scrollbars(v)
			}
			if v, ok := s.getStaticBool(props, s.keys.followEnd); ok && v {
				el.FollowEnd()
			}
			if key := s.getStaticString(props, s.keys.scrollKey); key != "" {
				el = el.TrackScroll(s.scrollStateFor(key))
			}
		}
		s.applyCommonProps(el, props, propsVal)
		s.mountElementChildren(el, childrenVal)
		return s.wrapElement(el), nil

	case elemSpacer:
		el := ui.Spacer()
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemDivider:
		el := ui.Divider()
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemText:
		return s.mountText(props, propsVal, childrenVal)

	case elemButton:
		return s.mountButton(false, props, propsVal, childrenVal)

	case elemPrimaryButton:
		return s.mountButton(true, props, propsVal, childrenVal)

	case elemBadge:
		el := s.makeStringElement(childrenVal, func(str string) ui.Element { return ui.Badge(str) }, func(fn func() string) ui.Element { return ui.Badge(fn) })
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemLink:
		url := s.getStaticString(props, s.keys.url)
		if url == "" {
			url = s.getStaticString(props, s.keys.href)
		}
		if !s.app.opts.Security.Capabilities.OpenURL {
			url = "" // renders as a link, but clicking opens nothing
		}
		el := s.makeStringElement(childrenVal, func(str string) ui.Element { return ui.Link(str, url) }, func(fn func() string) ui.Element { return ui.Link(fn, url) })
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemSpinner:
		el := ui.Spinner()
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemProgressBar:
		el := s.mountProgressBar(props, propsVal)
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemMeter:
		el := s.mountMeter(props, propsVal)
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemAvatar:
		name := s.getStaticString(props, s.keys.name)
		if name == "" {
			name = s.getStaticString(props, s.keys.label)
		}
		el := ui.Avatar(name, nil)
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemTextInput:
		return s.mountTextInput(false, props, propsVal)

	case elemSearchField:
		return s.mountTextInput(true, props, propsVal)

	case elemNumberInput:
		return s.mountNumberInput(props, propsVal)

	case elemEditableText:
		return s.mountEditableText(props, propsVal)

	case elemCheckbox:
		return s.mountBoolWidget(elemCheckbox, props, propsVal, childrenVal)

	case elemSwitch:
		return s.mountBoolWidget(elemSwitch, props, propsVal, childrenVal)

	case elemToggle:
		return s.mountBoolWidget(elemToggle, props, propsVal, childrenVal)

	case elemRadio:
		return s.mountRadio(props, propsVal, childrenVal)

	case elemRadioGroup:
		el := ui.RadioGroup(func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemSlider:
		return s.mountSlider(false, props, propsVal)

	case elemStepSlider:
		return s.mountSlider(true, props, propsVal)

	case elemStepper:
		return s.mountStepper(props, propsVal)

	case elemRating:
		return s.mountRating(props, propsVal)

	case elemSelect:
		return s.mountSelect(props, propsVal)

	case elemSegmented:
		return s.mountChoice(false, props, propsVal)

	case elemTabs:
		return s.mountChoice(true, props, propsVal)

	case elemTabPanels:
		return s.mountTabPanels(props, propsVal, childrenVal)

	case elemAccordion:
		el := ui.Accordion(func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemAccordionItem:
		title := s.getStaticString(props, s.keys.title)
		openSig := s.bindBoolSignalProp(props, propsVal, s.keys.open, false)
		el := ui.AccordionItem(title, openSig, func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemCollapsible:
		label := s.getStaticString(props, s.keys.label)
		if label == "" {
			label = s.getStaticString(props, s.keys.title)
		}
		openSig := s.bindBoolSignalProp(props, propsVal, s.keys.open, false)
		el := ui.Collapsible(label, openSig, func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemDialog:
		openSig := s.bindBoolSignalProp(props, propsVal, s.keys.open, false)
		ui.Dialog(openSig, func(panel ui.Element) {
			if props != nil {
				s.applyClassProp(props, propsVal, func(a ...style.Attr) { panel.Style(a...) })
				s.applyStyleProp(props, propsVal, func(a ...style.Attr) { panel.Style(a...) })
			}
			_ = s.mountChildrenCallback(childrenVal)
		})
		return engine.Undefined(), nil

	case elemOverlay:
		ui.Overlay(func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		return engine.Undefined(), nil

	case elemSidebar:
		selSig := s.bindStringSignalProp(props, propsVal, s.keys.selected, "")
		el := ui.Sidebar(selSig, func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemSidebarSection:
		title := s.getStaticString(props, s.keys.title)
		openSig := s.bindBoolSignalProp(props, propsVal, s.keys.open, true)
		el := ui.SidebarSection(title, openSig, func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemSidebarItem:
		id := s.getStaticString(props, s.keys.id)
		label := s.getStaticString(props, s.keys.label)
		if label == "" && childrenVal.IsString() {
			label = valueToString(s.r, childrenVal)
		}
		el := ui.SidebarItem(id, nil, label)
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemToolbar:
		el := ui.Toolbar(func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemForm:
		el := ui.Form(func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemField:
		label := s.getStaticString(props, s.keys.label)
		fe := ui.Field(label, func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(fe.Element, props, propsVal)
		return s.wrapElement(fe.Element), nil

	case elemFieldset:
		legend := s.getStaticString(props, s.keys.legend)
		if legend == "" {
			legend = s.getStaticString(props, s.keys.title)
		}
		el := ui.Fieldset(legend, func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		s.applyCommonProps(el, props, propsVal)
		return s.wrapElement(el), nil

	case elemIcon:
		return s.mountIcon(props, propsVal)
	case elemImage:
		return s.mountImage(props, propsVal)
	case elemMarkdown:
		return s.mountMarkdown(props, propsVal)
	case elemAlertDialog:
		return engine.Undefined(), s.mountAlertDialog(props, propsVal)
	case elemPopover:
		return s.mountPopover(props, propsVal, childrenVal)
	case elemModal:
		return engine.Undefined(), s.mountModal(props, propsVal, childrenVal)
	case elemSplit:
		return s.mountSplit(props, propsVal, childrenVal)
	case elemShow:
		return engine.Undefined(), s.mountShow(props, propsVal, childrenVal)

	case elemFor:
		return engine.Undefined(), s.mountFor(props, propsVal, childrenVal)

	case elemList:
		return s.mountList(props, propsVal, childrenVal)

	case elemDynamic:
		ui.Dynamic(func() {
			_ = s.mountChildrenCallback(childrenVal)
		})
		return engine.Undefined(), nil
	}

	return engine.Undefined(), fmt.Errorf("tsx: unsupported element kind %d", kind)
}

// --- Specific widget builders ---

func (s *session) makeStringElement(childrenVal engine.Value, makeStatic func(string) ui.Element, makeDyn func(func() string) ui.Element) ui.Element {
	if childrenVal.IsUndefined() || childrenVal.IsNull() {
		return makeStatic("")
	}
	if childrenVal.IsObject() {
		o := childrenVal.AsObject()
		// Fastest path: direct *jsSignal, *boundSignal, or *jsMemo -> ZERO JS bytecode execution on update!
		if sig, bs := extractJSSignal(childrenVal); sig != nil {
			return makeDyn(func() string { return valueToString(s.r, sig.sig.Get()) })
		} else if bs != nil {
			return makeDyn(func() string {
				v, err := bs.get(s.r)
				if err != nil {
					return ""
				}
				return valueToString(s.r, v)
			})
		}
		if memo := extractJSMemo(childrenVal); memo != nil {
			return makeDyn(func() string { return valueToString(s.r, memo.memo.Get()) })
		}
		if engine.IsCallable(childrenVal) {
			return makeDyn(func() string {
				v, err := s.callFn(o, engine.Undefined(), nil)
				if err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
					return ""
				}
				return valueToString(s.r, v)
			})
		}
	}
	return makeStatic(valueToString(s.r, childrenVal))
}

func (s *session) mountText(props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	el := s.makeStringElement(childrenVal,
		func(str string) ui.Element { return ui.Text(str) },
		func(fn func() string) ui.Element { return ui.Text(fn) },
	)
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

// primaryButtonAttr 是插件 PrimaryButton 的宿主同口径外观:
// 中性实心(solid/solidHover/solidActive/solidText 令牌,与宿主
// rkit BtnPrimary 的 BgSolid 组一致),不再直通 mygo 原生
// PrimaryButton 的强调色实心;disabled 变中性灰(disabledBg 底+
// disabledText 字+controlBorder 边,与宿主禁用按钮同口径),不靠
// 整体降透明度。令牌经主题信号动态解析,皮肤/明暗切换跟随;
// 无宿主令牌时回退 Palette 组。
func (s *session) primaryButtonAttr() style.Attr {
	return style.Dynamic(func() style.Attr {
		solid, _ := s.app.resolveSemanticColor("solid")
		hover, _ := s.app.resolveSemanticColor("solid-hover")
		active, _ := s.app.resolveSemanticColor("solid-active")
		fg, _ := s.app.resolveSemanticColor("solid-text")
		disabledBg, _ := s.app.resolveSemanticColor("disabled-bg")
		disabledFg, _ := s.app.resolveSemanticColor("disabled-text")
		disabledBorder, _ := s.app.resolveSemanticColor("control-border")
		return style.Of(
			style.Background(solid), style.TextColor(fg),
			style.BorderWidth(0),
			style.Hover(style.Background(hover)),
			style.Pressed(style.Background(active)),
			// Opacity(2) 预补偿框架 disabled 自动半透明(与 0.5
			// 相乘回 1;宿主关自动变暗时钳到 1,不溢出),使禁用
			// 灰底/字色按令牌原值呈现而非再淡一层。
			style.Disabled(
				style.Opacity(2),
				style.Background(disabledBg), style.TextColor(disabledFg),
				style.BorderWidth(1), style.BorderColor(disabledBorder),
			),
		)
	})
}

func (s *session) mountButton(primary bool, props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	// PrimaryButton 与普通 Button 同走原生 Button 骨架,主操作
	// 外观由 primaryButtonAttr 覆盖(见上);插件自己的 class/
	// style 在 applyCommonProps 里后应用,仍可覆盖。
	makeBtnStatic := ui.Button[string]
	makeBtnDyn := ui.Button[func() string]

	var el ui.Element
	// Check if children are rich elements (a mount callback that produces elements)
	// vs text/reactive-string.
	if childrenVal.IsUndefined() || childrenVal.IsNull() {
		el = makeBtnStatic("")
	} else if childrenVal.IsString() || childrenVal.IsNumber() {
		el = makeBtnStatic(valueToString(s.r, childrenVal))
	} else if childrenVal.IsObject() {
		o := childrenVal.AsObject()
		if _, isThunk := o.Internal().(*jsxThunk); isThunk {
			el = makeBtnStatic("")
			el.Children(func() { _ = s.mountValue(childrenVal) })
		} else if jSig, gSig := extractJSSignal(childrenVal); jSig != nil || gSig != nil {
			el = s.makeStringElement(childrenVal, makeBtnStatic, makeBtnDyn)
		} else if extractJSMemo(childrenVal) != nil {
			el = s.makeStringElement(childrenVal, makeBtnStatic, makeBtnDyn)
		} else if engine.IsCallable(childrenVal) {
			el = s.makeStringElement(childrenVal, makeBtnStatic, makeBtnDyn)
		} else {
			el = makeBtnStatic(valueToString(s.r, childrenVal))
		}
	} else {
		el = makeBtnStatic(valueToString(s.r, childrenVal))
	}

	if primary {
		el.Style(s.primaryButtonAttr())
	}
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountProgressBar(props *engine.Object, propsVal engine.Value) ui.Element {
	if props == nil {
		return ui.ProgressBar(0.0)
	}
	if fn, ok := s.getDynamicFloat(props, propsVal, s.keys.value); ok {
		return ui.ProgressBar(fn)
	}
	v, _ := s.getStaticFloat(props, s.keys.value)
	return ui.ProgressBar(v)
}

func (s *session) mountMeter(props *engine.Object, propsVal engine.Value) ui.Element {
	lo, _ := s.getStaticFloat(props, s.keys.min)
	hi, hasHi := s.getStaticFloat(props, s.keys.max)
	if !hasHi {
		hi = 100
	}
	if props != nil {
		if fn, ok := s.getDynamicFloat(props, propsVal, s.keys.value); ok {
			return ui.Meter(fn, lo, hi, nil)
		}
	}
	v, _ := s.getStaticFloat(props, s.keys.value)
	return ui.Meter(v, lo, hi, nil)
}

func (s *session) mountTextInput(search bool, props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	sig := s.bindStringSignalProp(props, propsVal, s.keys.value, "")
	var ti *ui.TextInputElement
	if search {
		ti = ui.SearchField(sig)
	} else {
		ti = ui.TextInput(sig)
	}
	if props != nil {
		if fn, ok := s.getDynamicString(props, propsVal, s.keys.placeholder); ok {
			ti.Placeholder(fn)
		} else if ph := s.getStaticString(props, s.keys.placeholder); ph != "" {
			ti.Placeholder(ph)
		}
		if fn, ok := s.getDynamicBool(props, propsVal, s.keys.password); ok {
			ti.Password(fn)
		} else if pw, ok := s.getStaticBool(props, s.keys.password); ok && pw {
			ti.Password(true)
		}
		if ml, ok := s.getStaticBool(props, s.keys.multiline); ok && ml {
			ti.Multiline(true)
		}
		if maxLen, ok := s.getStaticInt(props, s.keys.maxLength); ok && maxLen > 0 {
			ti.MaxLength(maxLen)
		}
		if fn := s.getCallbackProp(props, s.keys.onSubmit); fn != nil {
			ti.OnSubmit(func() {
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{jsString(ui.Untrack(sig.Get))}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
		if fn := s.getCallbackProp(props, s.keys.onChange); fn != nil {
			ti.OnChange(func() {
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{jsString(ui.Untrack(sig.Get))}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
	}
	s.applyCommonProps(ti.Element, props, propsVal)
	// UED 批4:插件输入框与宿主同口径——2px 内嵌焦点环
	// (focus-visible 才显示);没写 label 时以 placeholder
	// 兜底无障碍名,不让读屏念到无名输入框。显式 label
	// 仍是作者纪律(ada check 提示),兜底不替代可见标签。
	ti.Element.FocusRingOffset(-2)
	if s.getStaticString(props, s.keys.label) == "" {
		if ph := s.getStaticString(props, s.keys.placeholder); ph != "" {
			ti.Element.Label(ph)
		}
	}
	return s.wrapElement(ti.Element), nil
}

func (s *session) mountNumberInput(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	lo, _ := s.getStaticFloat(props, s.keys.min)
	hi, hasHi := s.getStaticFloat(props, s.keys.max)
	if !hasHi {
		hi = 100
	}
	step, hasStep := s.getStaticFloat(props, s.keys.step)
	if !hasStep {
		step = 1
	}
	sig := s.bindFloatSignalProp(props, propsVal, s.keys.value, lo)
	el := ui.NumberInput(sig, lo, hi, step)
	el.Element.FocusRingOffset(-2) // 与 TextInput 同焦点环口径
	s.wireFloatOnChange(el.Element, props, sig)
	s.applyCommonProps(el.Element, props, propsVal)
	return s.wrapElement(el.Element), nil
}

func (s *session) mountEditableText(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	sig := s.bindStringSignalProp(props, propsVal, s.keys.value, "")
	el := ui.EditableText(sig)
	el.FocusRingOffset(-2) // 与 TextInput 同焦点环口径
	if props != nil {
		if fn := s.getCallbackProp(props, s.keys.onChange); fn != nil {
			el.OnChange(func() {
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{jsString(ui.Untrack(sig.Get))}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
	}
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountBoolWidget(kind elemKind, props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	label := s.getStaticString(props, s.keys.label)
	if label == "" {
		label = s.readStaticChildText(childrenVal)
	}
	key := s.keys.checked
	if kind != elemCheckbox {
		if props != nil && props.HasOwnProperty(s.keys.on) {
			key = s.keys.on
		} else if props != nil && props.HasOwnProperty(s.keys.value) {
			key = s.keys.value
		}
	}
	sig := s.bindBoolSignalProp(props, propsVal, key, false)
	var el ui.Element
	switch kind {
	case elemCheckbox:
		el = ui.Checkbox(sig, label)
	case elemSwitch:
		el = ui.Switch(sig, label)
	case elemToggle:
		el = ui.Toggle(sig, label)
	}
	if props != nil {
		if fn := s.getCallbackProp(props, s.keys.onChange); fn != nil {
			el.OnChange(func() {
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.Bool(ui.Untrack(sig.Get))}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
	}
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountRadio(props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	label := s.getStaticString(props, s.keys.label)
	if label == "" {
		label = s.readStaticChildText(childrenVal)
	}
	val := s.getStaticString(props, s.keys.value)
	selSig := s.bindStringSignalProp(props, propsVal, s.keys.selected, "")
	el := ui.Radio(selSig, val, label)
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountSlider(stepped bool, props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	lo, _ := s.getStaticFloat(props, s.keys.min)
	hi, hasHi := s.getStaticFloat(props, s.keys.max)
	if !hasHi {
		hi = 100
	}
	sig := s.bindFloatSignalProp(props, propsVal, s.keys.value, lo)
	var el ui.Element
	if stepped {
		step, hasStep := s.getStaticFloat(props, s.keys.step)
		if !hasStep {
			step = 1
		}
		el = ui.StepSlider(sig, lo, hi, step)
	} else {
		el = ui.Slider(sig, lo, hi)
	}
	s.wireFloatOnChange(el, props, sig)
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountStepper(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	lo, _ := s.getStaticFloat(props, s.keys.min)
	hi, hasHi := s.getStaticFloat(props, s.keys.max)
	if !hasHi {
		hi = 100
	}
	step, hasStep := s.getStaticFloat(props, s.keys.step)
	if !hasStep {
		step = 1
	}
	sig := s.bindFloatSignalProp(props, propsVal, s.keys.value, lo)
	el := ui.Stepper(sig, lo, hi, step)
	s.wireFloatOnChange(el, props, sig)
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountRating(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	maxVal, hasMax := s.getStaticInt(props, s.keys.max)
	if !hasMax || maxVal <= 0 {
		maxVal = 5
	}
	sig := s.bindIntSignalProp(props, propsVal, s.keys.value, 0)
	el := ui.Rating(sig, maxVal)
	if props != nil {
		if fn := s.getCallbackProp(props, s.keys.onChange); fn != nil {
			el.OnChange(func() {
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.Int64Value(int64(ui.Untrack(sig.Get)))}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
	}
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountSelect(props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	key := s.keys.value
	if props != nil && props.HasOwnProperty(s.keys.selected) {
		key = s.keys.selected
	}
	sig := s.bindStringSignalProp(props, propsVal, key, "")
	var el ui.Element
	if props != nil {
		desc, ok := props.GetOwnProperty(s.keys.options)
		if ok && desc.IsAccessorDescriptor() && desc.GetterObject() != nil {
			getter := desc.GetterObject()
			el = ui.Select(sig, func() []string {
				v, err := s.callFn(getter, propsVal, nil)
				if err != nil || !engine.IsArray(v) {
					return nil
				}
				return jsArrayToStrings(s.r, v.AsObject())
			})
		} else if ok && engine.IsArray(desc.Value) {
			el = ui.Select(sig, jsArrayToStrings(s.r, desc.Value.AsObject()))
		} else {
			el = ui.Select(sig, []string{})
		}
	} else {
		el = ui.Select(sig, []string{})
	}
	if props != nil {
		if fn := s.getCallbackProp(props, s.keys.onChange); fn != nil {
			el.OnChange(func() {
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{jsString(ui.Untrack(sig.Get))}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
	}
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

func (s *session) mountChoice(tabs bool, props *engine.Object, propsVal engine.Value) (engine.Value, error) {
	key := s.keys.selected
	if props != nil && !props.HasOwnProperty(s.keys.selected) && props.HasOwnProperty(s.keys.value) {
		key = s.keys.value
	}
	var labels []string
	if props != nil {
		for _, lk := range []engine.PropertyKey{s.keys.labels, s.keys.options} {
			v, ok := s.readPropUntracked(props, lk)
			if !ok {
				continue
			}
			if engine.IsArray(v) {
				labels = jsArrayToStrings(s.r, v.AsObject())
				break
			}
			// 内置插件的现行写法 options="右栏,底部页签":逗号串
			// 与 labels 数组等价(UED 批3;此前只认数组,分段控件
			// 塌成一条空线且点选回传整数打坏字符串状态)。
			if v.IsString() {
				for _, part := range strings.Split(valueToString(s.r, v), ",") {
					if part = strings.TrimSpace(part); part != "" {
						labels = append(labels, part)
					}
				}
				break
			}
		}
	}
	// value/selected 为字符串时走字符串模式:选中项按标签匹配,
	// onChange 回传标签字符串;数字模式口径不变。
	stringMode := false
	if props != nil {
		if v, ok := s.readPropUntracked(props, key); ok && v.IsString() {
			stringMode = true
		}
	}
	var sig *ui.Signal[int]
	if stringMode {
		sig = bindSignalProp(s, props, propsVal, key, 0,
			func(v engine.Value) (int, bool) {
				if v.IsString() {
					want := valueToString(s.r, v)
					for i, label := range labels {
						if label == want {
							return i, true
						}
					}
					return 0, true
				}
				return valueToInt(v)
			},
			func(n int) engine.Value {
				if n >= 0 && n < len(labels) {
					return jsString(labels[n])
				}
				return engine.Int64Value(int64(n))
			})
	} else {
		sig = s.bindIntSignalProp(props, propsVal, key, 0)
	}
	var ch *ui.ChoiceElement
	if tabs {
		ch = ui.Tabs(sig, labels...)
	} else {
		ch = ui.Segmented(sig, labels...)
	}
	if props != nil {
		if fe, ok := s.getStaticBool(props, s.keys.fillEqually); ok && fe {
			ch.FillEqually()
		}
		if fn := s.getCallbackProp(props, s.keys.onChange); fn != nil {
			ch.OnChange(func() {
				n := ui.Untrack(sig.Get)
				arg := engine.Int64Value(int64(n))
				if stringMode && n >= 0 && n < len(labels) {
					arg = jsString(labels[n])
				}
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{arg}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
	}
	s.applyCommonProps(ch.Element, props, propsVal)
	return s.wrapElement(ch.Element), nil
}

func (s *session) mountTabPanels(props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	key := s.keys.selected
	if props != nil && !props.HasOwnProperty(s.keys.selected) && props.HasOwnProperty(s.keys.value) {
		key = s.keys.value
	}
	sig := s.bindIntSignalProp(props, propsVal, key, 0)
	var panels []func()
	if engine.IsArray(childrenVal) {
		for _, item := range jsArrayValues(s.r, childrenVal.AsObject()) {
			it := item
			panels = append(panels, func() { _ = s.mountValue(it) })
		}
	}
	el := ui.TabPanels(sig, panels...)
	s.applyCommonProps(el, props, propsVal)
	return s.wrapElement(el), nil
}

// --- Fine-grained control flow: Show, For, List ---

func (s *session) mountShow(props *engine.Object, propsVal, childrenVal engine.Value) error {
	var fallbackFn func()
	if props != nil {
		if desc, ok := props.GetOwnProperty(s.keys.fallback); ok {
			fbVal := desc.Value
			if desc.IsAccessorDescriptor() && desc.GetterObject() != nil {
				getter := desc.GetterObject()
				fallbackFn = func() {
					v, err := s.callFn(getter, propsVal, nil)
					if err != nil {
						s.app.reportError(formatRuntimeError(s.r, err))
						return
					}
					_ = s.mountValue(v)
				}
			} else if !fbVal.IsNullish() {
				fallbackFn = func() { _ = s.mountValue(fbVal) }
			}
		}
	}
	thenFn := func() {
		if err := s.mountChildrenCallback(childrenVal); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	}
	condFn := func() bool {
		if props == nil {
			return false
		}
		desc, ok := props.GetOwnProperty(s.keys.when)
		if !ok {
			return false
		}
		if desc.IsAccessorDescriptor() && desc.GetterObject() != nil {
			v, err := s.callFn(desc.GetterObject(), propsVal, nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return false
			}
			return valueToBool(v)
		}
		if engine.IsCallable(desc.Value) {
			v, err := s.callFn(desc.Value.AsObject(), engine.Undefined(), nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return false
			}
			return valueToBool(v)
		}
		return valueToBool(desc.Value)
	}
	if fallbackFn != nil {
		ui.Show(condFn, thenFn, fallbackFn)
	} else {
		ui.Show(condFn, thenFn)
	}
	return nil
}

// forItem pairs a JS value with its computed comparable key for ui.For / ui.List.
// Index is tracked separately via reactive signals so reordering moves native
// rows in O(1) without remounting them.
type forItem struct {
	val engine.Value
	key forKey
}

// forKey is a comparable Go key representing any JS primitive or object identity.
type forKey struct {
	kind uint8
	num  float64
	str  string
	ptr  *engine.Object
}

func makeForKey(r *engine.Realm, v engine.Value, fallbackIdx int) forKey {
	switch {
	case v.IsString():
		return forKey{kind: 1, str: valueToString(r, v)}
	case v.IsNumber():
		return forKey{kind: 2, num: v.AsNumber()}
	case v.IsObject():
		return forKey{kind: 3, ptr: v.AsObject()}
	case v.IsBool():
		if v.AsBool() {
			return forKey{kind: 4, num: 1}
		}
		return forKey{kind: 4, num: 0}
	default:
		return forKey{kind: 5, num: float64(fallbackIdx)}
	}
}

func (s *session) mountFor(props *engine.Object, propsVal, childrenVal engine.Value) error {
	if !engine.IsCallable(childrenVal) {
		return nil
	}
	renderFn := childrenVal.AsObject()
	keyFn := s.getCallbackProp(props, s.keys.key)
	itemsFn := s.readForItems(props, propsVal, keyFn)

	// Keep per-key index signals so reordering updates only index() without remounting rows.
	// Set them in a Watch's apply (untracked, non-owned) rather than inside
	// ui.For's compute function. The items go through a memo first: a
	// constant list reads no signal, and a Watch reading nothing is
	// reported in development, while one reading a memo that never changes
	// is not.
	var latestItems []forItem
	itemsVer := ui.NewSignal(0)
	idxSigs := make(map[forKey]*ui.Signal[int])
	latestIdx := make(map[forKey]int)

	itemsMemo := ui.NewMemoFunc(itemsFn, nil)
	ui.WatchFunc(itemsMemo.Get, func(items, _ []forItem) {
		latestItems = items
		for i, it := range items {
			latestIdx[it.key] = i
			if sig, ok := idxSigs[it.key]; ok && ui.Untrack(sig.Get) != i {
				sig.Set(i)
			}
		}
		itemsVer.Set(ui.Untrack(itemsVer.Get) + 1)
	}, nil)

	ui.For(func() []forItem {
		_ = itemsVer.Get()
		return latestItems
	}, func(it forItem) forKey { return it.key }, func(it forItem) {
		k := it.key
		idxSig := ui.NewSignal(latestIdx[k])
		idxSigs[k] = idxSig
		ui.OnCleanup(func() { delete(idxSigs, k) })

		idxGetter := s.r.NewNativeFunction(s.r.InternGoString("index"), 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
			return engine.Int64Value(int64(idxSig.Get())), nil
		})
		res, err := s.callFn(renderFn, engine.Undefined(), []engine.Value{it.val, engine.ObjectValue(idxGetter)})
		if err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
			return
		}
		if err := s.mountValue(res); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	})
	return nil
}

func (s *session) mountList(props *engine.Object, propsVal, childrenVal engine.Value) (engine.Value, error) {
	if !engine.IsCallable(childrenVal) {
		return engine.Undefined(), nil
	}
	renderFn := childrenVal.AsObject()
	keyFn := s.getCallbackProp(props, s.keys.key)
	itemsFn := s.readForItems(props, propsVal, keyFn)

	listEl := ui.List(itemsFn, func(it forItem) forKey { return it.key }, func(it forItem, row ui.ListRow) {
		rowObj := s.r.NewObjectCap(2)
		rowObj.DefineOwnDataFast(s.r, s.keys.index, engine.ObjectValue(
			s.r.NewNativeFunction(s.r.InternGoString("index"), 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
				return engine.Int64Value(int64(row.Index())), nil
			}),
		), attrDefault)
		rowObj.DefineOwnDataFast(s.r, s.keys.selected, engine.ObjectValue(
			s.r.NewNativeFunction(s.r.InternGoString("selected"), 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
				return engine.Bool(row.Selected()), nil
			}),
		), attrDefault)

		res, err := s.callFn(renderFn, engine.Undefined(), []engine.Value{it.val, engine.ObjectValue(rowObj)})
		if err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
			return
		}
		if err := s.mountValue(res); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	})

	if props != nil {
		if h, ok := s.getStaticFloat(props, s.keys.rowHeight); ok && h > 0 {
			listEl.RowHeight(float32(h))
		}
		if eh, ok := s.getStaticFloat(props, s.keys.estimatedRowHeight); ok && eh > 0 {
			listEl.EstimatedRowHeight(float32(eh))
		}
		if ov, ok := s.getStaticInt(props, s.keys.overscan); ok && ov > 0 {
			listEl.Overscan(ov)
		}
		if fn := s.getCallbackProp(props, s.keys.onActivate); fn != nil {
			listEl.OnActivate(func(it forItem) {
				if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{it.val}); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
		}
	}
	s.applyCommonProps(listEl.Element, props, propsVal)
	return s.wrapElement(listEl.Element), nil
}

func (s *session) readForItems(props *engine.Object, propsVal engine.Value, keyFn *engine.Object) func() []forItem {
	return func() []forItem {
		if props == nil {
			return nil
		}
		desc, ok := props.GetOwnProperty(s.keys.each)
		if !ok {
			return nil
		}
		var v engine.Value
		if desc.IsAccessorDescriptor() && desc.GetterObject() != nil {
			var err error
			v, err = s.callFn(desc.GetterObject(), propsVal, nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return nil
			}
		} else if engine.IsCallable(desc.Value) {
			var err error
			v, err = s.callFn(desc.Value.AsObject(), engine.Undefined(), nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return nil
			}
		} else {
			v = desc.Value
		}
		if !engine.IsArray(v) {
			return nil
		}
		vals := jsArrayValues(s.r, v.AsObject())
		out := make([]forItem, len(vals))
		for i, x := range vals {
			var k forKey
			if keyFn != nil {
				kv, err := s.callFn(keyFn, engine.Undefined(), []engine.Value{x, engine.Int64Value(int64(i))})
				if err == nil && !kv.IsUndefined() {
					k = makeForKey(s.r, kv, i)
				} else {
					k = makeForKey(s.r, x, i)
				}
			} else {
				k = makeForKey(s.r, x, i)
			}
			out[i] = forItem{val: x, key: k}
		}
		return out
	}
}

// --- Common props & event wiring ---

func (s *session) mountElementChildren(el ui.Element, childrenVal engine.Value) {
	if childrenVal.IsUndefined() || childrenVal.IsNull() {
		return
	}
	el.Children(func() {
		if err := s.mountChildrenCallback(childrenVal); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	})
}

func (s *session) mountChildrenCallback(childrenVal engine.Value) error {
	if childrenVal.IsUndefined() || childrenVal.IsNull() || childrenVal.IsBool() {
		return nil
	}
	if childrenVal.IsString() || childrenVal.IsNumber() {
		ui.Text(valueToString(s.r, childrenVal))
		return nil
	}
	if childrenVal.IsObject() {
		o := childrenVal.AsObject()
		if _, isThunk := o.Internal().(*jsxThunk); isThunk {
			return s.mountValue(childrenVal)
		}
		if engine.IsCallable(childrenVal) {
			res, err := s.callFn(o, engine.Undefined(), nil)
			if err != nil {
				return err
			}
			if !res.IsUndefined() {
				return s.mountValue(res)
			}
			return nil
		}
	}
	return s.mountValue(childrenVal)
}

func (s *session) applyCommonProps(el ui.Element, props *engine.Object, propsVal engine.Value) {
	if props == nil {
		return
	}
	// Class first, style after: style overrides class.
	s.applyClassProp(props, propsVal, func(a ...style.Attr) { el.Style(a...) })
	// Style (static, per-property reactive, or dynamic)
	s.applyStyleProp(props, propsVal, func(a ...style.Attr) { el.Style(a...) })

	// Disabled
	if fn, ok := s.getDynamicBool(props, propsVal, s.keys.disabled); ok {
		el.Disabled(fn)
	} else if v, ok := s.getStaticBool(props, s.keys.disabled); ok && v {
		el.Disabled(true)
	}

	// Accessibility Label
	if fn, ok := s.getDynamicString(props, propsVal, s.keys.label); ok {
		el.Label(fn)
	} else if v := s.getStaticString(props, s.keys.label); v != "" {
		el.Label(v)
	}

	// Key (for automation / identification)
	if v := s.getStaticString(props, s.keys.key); v != "" {
		el.Key(v)
	}

	// Tooltip
	if fn, ok := s.getDynamicString(props, propsVal, s.keys.tooltip); ok {
		el.Tooltip(fn)
	} else if v := s.getStaticString(props, s.keys.tooltip); v != "" {
		el.Tooltip(v)
	}

	// Boolean flags
	if v, ok := s.getStaticBool(props, s.keys.focusable); ok && v {
		el.Focusable()
	}
	// autoFocus 支持动态布尔(提问表单首选项 autoFocus={i===0} 这类
	// 按数据决定的落焦);挂载时为真才请求焦点,之后变真不抢焦点。
	if fn, ok := s.getDynamicBool(props, propsVal, s.keys.autoFocus); ok {
		if fn() {
			el.AutoFocus()
		}
	} else if v, ok := s.getStaticBool(props, s.keys.autoFocus); ok && v {
		el.AutoFocus()
	}
	if v, ok := s.getStaticBool(props, s.keys.selectable); ok && v {
		el.Selectable()
	}
	if fn, ok := s.getDynamicBool(props, propsVal, s.keys.readOnly); ok {
		el.ReadOnly(fn)
	} else if v, ok := s.getStaticBool(props, s.keys.readOnly); ok && v {
		el.ReadOnly(true)
	}
	if fn, ok := s.getDynamicBool(props, propsVal, s.keys.passThrough); ok {
		el.PassThrough(fn)
	} else if v, ok := s.getStaticBool(props, s.keys.passThrough); ok && v {
		el.PassThrough(true)
	}

	// Event handlers
	if fn := s.getCallbackProp(props, s.keys.onClick); fn != nil {
		el.OnClick(func() {
			if _, err := s.callFn(fn, engine.Undefined(), nil); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onHover); fn != nil {
		el.OnHover(func(in bool) {
			if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.Bool(in)}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onPress); fn != nil {
		el.OnPress(func(down bool) {
			if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.Bool(down)}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onFocus); fn != nil {
		el.OnFocus(func(focused bool) {
			if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.Bool(focused)}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onFocusLeave); fn != nil {
		el.OnFocusLeave(func() {
			if _, err := s.callFn(fn, engine.Undefined(), nil); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onPointerMove); fn != nil {
		el.OnPointerMove(func(x, y float32) {
			if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.NumberValue(float64(x)), engine.NumberValue(float64(y))}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onPointer); fn != nil {
		el.OnPointer(func(ev ui.PointerEvent) {
			o := s.r.NewObjectCap(5)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("x"), engine.NumberValue(float64(ev.X)), attrDefault)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("y"), engine.NumberValue(float64(ev.Y)), attrDefault)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("button"), engine.Int64Value(int64(ev.Button)), attrDefault)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("clicks"), engine.Int64Value(int64(ev.Clicks)), attrDefault)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("kind"), engine.Int64Value(int64(ev.Kind)), attrDefault)
			if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.ObjectValue(o)}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onKey); fn != nil {
		el.OnKey(func(ev ui.KeyEvent) bool {
			res, err := s.callFn(fn, engine.Undefined(), []engine.Value{s.makeKeyEventObj(ev)})
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return false
			}
			return valueToBool(res)
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onKeyUp); fn != nil {
		el.OnKeyUp(func(ev ui.KeyEvent) bool {
			res, err := s.callFn(fn, engine.Undefined(), []engine.Value{s.makeKeyEventObj(ev)})
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return false
			}
			return valueToBool(res)
		})
	}
	if fn := s.getCallbackProp(props, s.keys.onScroll); fn != nil {
		el.OnScroll(func(ev ui.ScrollEvent) bool {
			o := s.r.NewObjectCap(4)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("x"), engine.NumberValue(float64(ev.X)), attrDefault)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("y"), engine.NumberValue(float64(ev.Y)), attrDefault)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("dx"), engine.NumberValue(float64(ev.DX)), attrDefault)
			o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("dy"), engine.NumberValue(float64(ev.DY)), attrDefault)
			res, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.ObjectValue(o)})
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return false
			}
			return valueToBool(res)
		})
	}

	if v, ok := s.getStaticBool(props, s.keys.dragWindow); ok && v {
		el.DragWindow()
	}
	// role may be dynamic (radio vs checkbox by question kind):
	// follow its getter and re-apply on change.
	if fn, ok := s.getDynamicString(props, propsVal, s.keys.role); ok {
		ui.Watch(fn, func(v, _ string) {
			if r, ok := parseRole(v); ok {
				el.Role(r)
				el.Repaint()
			}
		})
	} else if role := s.getStaticString(props, s.keys.role); role != "" {
		if r, ok := parseRole(role); ok {
			el.Role(r)
		}
	}
	if fn, ok := s.getDynamicBool(props, propsVal, s.keys.expanded); ok {
		el.Expanded(fn)
	} else if v, ok := s.getStaticBool(props, s.keys.expanded); ok {
		el.Expanded(v)
	}
	// selected/checked are accessibility state only (aria-selected /
	// aria-checked plus the checked state a focus group enters on):
	// the plugin draws its own selected look via class, so the
	// framework's accent-fill Selected overlay must not paint over
	// it (UI v2: hover/selected surfaces are neutral, accent is a
	// small signal only).
	if fn, ok := s.getDynamicBool(props, propsVal, s.keys.selected); ok {
		el.AccessSelected(fn).Checked(fn)
	} else if v, ok := s.getStaticBool(props, s.keys.selected); ok {
		el.AccessSelected(v).Checked(v)
	}
	if fn, ok := s.getDynamicBool(props, propsVal, s.keys.checked); ok {
		el.Checked(fn)
	} else if v, ok := s.getStaticBool(props, s.keys.checked); ok {
		el.Checked(v)
	}
	// focusGroup="horizontal"|"vertical"|"both" makes the focusable
	// children one Tab stop with arrow/Home/End movement (tab lists,
	// radio groups, menus, option lists).
	switch s.getStaticString(props, s.keys.focusGroup) {
	case "horizontal":
		el.FocusGroup(ui.Horizontal)
	case "vertical":
		el.FocusGroup(ui.Vertical)
	case "both":
		el.FocusGroup(ui.Horizontal | ui.Vertical)
	}

	// Custom GPU drawing: onDraw={(p, rect) => ...}
	s.wireOnDraw(el, props)

	// Ref callback: ref={(el) => ...}
	if fn := s.getCallbackProp(props, s.keys.ref); fn != nil {
		if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{s.wrapElement(el)}); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	}
}

func (s *session) wrapElement(el ui.Element) engine.Value {
	if s.captureElement != nil {
		s.captureElement(el)
	}
	o := s.r.NewObjectCap(4)
	o.SetInternal(el)
	o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("focus"), engine.ObjectValue(
		s.r.NewNativeFunction(s.r.InternGoString("focus"), 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
			el.Focus()
			return engine.Undefined(), nil
		}),
	), attrDefault)
	o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("repaint"), engine.ObjectValue(
		s.r.NewNativeFunction(s.r.InternGoString("repaint"), 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
			el.Repaint()
			return engine.Undefined(), nil
		}),
	), attrDefault)
	o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("bounds"), engine.ObjectValue(
		s.r.NewNativeFunction(s.r.InternGoString("bounds"), 0, func(r *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
			b := el.Bounds()
			ro := r.NewObjectCap(4)
			ro.DefineOwnDataFast(r, r.KeyFromGoString("x"), engine.NumberValue(float64(b.X)), attrDefault)
			ro.DefineOwnDataFast(r, r.KeyFromGoString("y"), engine.NumberValue(float64(b.Y)), attrDefault)
			ro.DefineOwnDataFast(r, r.KeyFromGoString("width"), engine.NumberValue(float64(b.W)), attrDefault)
			ro.DefineOwnDataFast(r, r.KeyFromGoString("height"), engine.NumberValue(float64(b.H)), attrDefault)
			return engine.ObjectValue(ro), nil
		}),
	), attrDefault)
	o.DefineOwnDataFast(s.r, s.r.KeyFromGoString("scrollTo"), engine.ObjectValue(
		s.r.NewNativeFunction(s.r.InternGoString("scrollTo"), 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			x, _ := valueToFloat32(engine.Arg(args, 0))
			y, _ := valueToFloat32(engine.Arg(args, 1))
			el.ScrollTo(x, y)
			return engine.Undefined(), nil
		}),
	), attrDefault)
	return engine.ObjectValue(o)
}

func (s *session) wireFloatOnChange(el ui.Element, props *engine.Object, sig *ui.Signal[float64]) {
	if props == nil {
		return
	}
	if fn := s.getCallbackProp(props, s.keys.onChange); fn != nil {
		el.OnChange(func() {
			if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{engine.NumberValue(ui.Untrack(sig.Get))}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}
}

// --- Two-way & controlled signal binding helpers (zero untracked reads, zero owned writes!) ---

func bindSignalProp[T comparable](
	s *session,
	props *engine.Object,
	propsVal engine.Value,
	key engine.PropertyKey,
	def T,
	decode func(engine.Value) (T, bool),
	encode func(T) engine.Value,
) *ui.Signal[T] {
	if props == nil {
		return ui.NewSignal(def)
	}
	desc, ok := props.GetOwnProperty(key)
	if !ok {
		return ui.NewSignal(def)
	}
	if !desc.IsAccessorDescriptor() {
		if jSig, gSig := extractJSSignal(desc.Value); jSig != nil {
			return bindTwoWayJSSignal(jSig, def, decode, encode)
		} else if gSig != nil {
			return bindTwoWayGoSignal(s, gSig, def, decode, encode)
		}
		if engine.IsCallable(desc.Value) {
			return bindGetterSignalProp(s, desc.Value.AsObject(), engine.Undefined(), def, decode)
		}
		if v, ok := decode(desc.Value); ok {
			return ui.NewSignal(v)
		}
		return ui.NewSignal(def)
	}
	getter := desc.GetterObject()
	if getter == nil {
		return ui.NewSignal(def)
	}
	// If a JSX getter returns a two-way signal handle (e.g. value={props.value}),
	// bind it two-way instead of one-way.
	var peek engine.Value
	var peekErr error
	ui.Untrack(func() struct{} {
		peek, peekErr = s.callFn(getter, propsVal, nil)
		return struct{}{}
	})
	if peekErr == nil {
		if jSig, gSig := extractJSSignal(peek); jSig != nil {
			return bindTwoWayJSSignal(jSig, def, decode, encode)
		} else if gSig != nil {
			return bindTwoWayGoSignal(s, gSig, def, decode, encode)
		}
	}
	return bindGetterSignalProp(s, getter, propsVal, def, decode)
}

func bindTwoWayJSSignal[T comparable](
	jSig *jsSignal,
	def T,
	decode func(engine.Value) (T, bool),
	encode func(T) engine.Value,
) *ui.Signal[T] {
	type res struct {
		v  T
		ok bool
	}
	initVal := ui.Untrack(func() T {
		if v, ok := decode(jSig.sig.Get()); ok {
			return v
		}
		return def
	})
	goSig := ui.NewSignal(initVal)
	ui.WatchFunc(
		func() res {
			v, ok := decode(jSig.sig.Get())
			return res{v, ok}
		},
		func(cur, _ res) {
			if cur.ok && ui.Untrack(goSig.Get) != cur.v {
				goSig.Set(cur.v)
			}
		},
		func(a, b res) bool { return a == b },
	)
	ui.WatchFunc(
		goSig.Get,
		func(cur, _ T) {
			if prev, ok := decode(ui.Untrack(jSig.sig.Get)); !ok || prev != cur {
				jSig.sig.Set(encode(cur))
			}
		},
		func(a, b T) bool { return a == b },
	)
	return goSig
}

func bindTwoWayGoSignal[T comparable](
	s *session,
	gSig *boundSignal,
	def T,
	decode func(engine.Value) (T, bool),
	encode func(T) engine.Value,
) *ui.Signal[T] {
	type res struct {
		v  T
		ok bool
	}
	initVal := ui.Untrack(func() T {
		v, err := gSig.get(s.r)
		if err == nil {
			if val, ok := decode(v); ok {
				return val
			}
		}
		return def
	})
	goSig := ui.NewSignal(initVal)
	ui.WatchFunc(
		func() res {
			v, err := gSig.get(s.r)
			if err != nil {
				return res{}
			}
			val, ok := decode(v)
			return res{val, ok}
		},
		func(cur, _ res) {
			if cur.ok && ui.Untrack(goSig.Get) != cur.v {
				goSig.Set(cur.v)
			}
		},
		func(a, b res) bool { return a == b },
	)
	ui.WatchFunc(
		goSig.Get,
		func(cur, _ T) {
			prevV := ui.Untrack(func() engine.Value { v, _ := gSig.get(s.r); return v })
			if prev, ok := decode(prevV); !ok || prev != cur {
				_ = gSig.set(s.r, encode(cur))
			}
		},
		func(a, b T) bool { return a == b },
	)
	return goSig
}

func bindGetterSignalProp[T comparable](
	s *session,
	fn *engine.Object,
	thisVal engine.Value,
	def T,
	decode func(engine.Value) (T, bool),
) *ui.Signal[T] {
	type res struct {
		v  T
		ok bool
	}
	goSig := ui.NewSignal(def)
	// A getter of plain values reads no signal: read through a memo, so
	// that the Watch depends on something (see mountFor).
	got := ui.NewMemo(func() res {
		v, err := s.callFn(fn, thisVal, nil)
		if err != nil {
			return res{}
		}
		val, ok := decode(v)
		return res{val, ok}
	})
	ui.Watch(got.Get, func(cur, _ res) {
		if cur.ok && ui.Untrack(goSig.Get) != cur.v {
			goSig.Set(cur.v)
		}
	})
	return goSig
}

func (s *session) bindStringSignalProp(props *engine.Object, propsVal engine.Value, key engine.PropertyKey, def string) *ui.Signal[string] {
	return bindSignalProp(s, props, propsVal, key, def,
		func(v engine.Value) (string, bool) { return valueToString(s.r, v), true },
		jsString,
	)
}

func (s *session) bindBoolSignalProp(props *engine.Object, propsVal engine.Value, key engine.PropertyKey, def bool) *ui.Signal[bool] {
	return bindSignalProp(s, props, propsVal, key, def,
		func(v engine.Value) (bool, bool) { return valueToBool(v), true },
		engine.Bool,
	)
}

func (s *session) bindFloatSignalProp(props *engine.Object, propsVal engine.Value, key engine.PropertyKey, def float64) *ui.Signal[float64] {
	return bindSignalProp(s, props, propsVal, key, def,
		valueToFloat64,
		engine.NumberValue,
	)
}

func (s *session) bindIntSignalProp(props *engine.Object, propsVal engine.Value, key engine.PropertyKey, def int) *ui.Signal[int] {
	return bindSignalProp(s, props, propsVal, key, def,
		valueToInt,
		func(n int) engine.Value { return engine.Int64Value(int64(n)) },
	)
}

// --- Prop extraction helpers ---

// readPropUntracked reads an own property from props, evaluating a JSX getter
// inside ui.Untrack if it is an accessor descriptor.
func (s *session) readPropUntracked(props *engine.Object, key engine.PropertyKey) (engine.Value, bool) {
	if props == nil {
		return engine.Undefined(), false
	}
	desc, ok := props.GetOwnProperty(key)
	if !ok {
		return engine.Undefined(), false
	}
	if desc.IsAccessorDescriptor() {
		getter := desc.GetterObject()
		if getter == nil {
			return engine.Undefined(), false
		}
		var out engine.Value
		var callErr error
		ui.Untrack(func() struct{} {
			out, callErr = s.callFn(getter, engine.ObjectValue(props), nil)
			return struct{}{}
		})
		if callErr != nil {
			s.app.reportError(formatRuntimeError(s.r, callErr))
			return engine.Undefined(), false
		}
		return out, true
	}
	return desc.Value, true
}

func (s *session) readStaticChildText(childrenVal engine.Value) string {
	if childrenVal.IsUndefined() || childrenVal.IsNull() {
		return ""
	}
	if engine.IsCallable(childrenVal) {
		var out engine.Value
		var callErr error
		ui.Untrack(func() struct{} {
			out, callErr = s.callFn(childrenVal.AsObject(), engine.Undefined(), nil)
			return struct{}{}
		})
		if callErr != nil {
			s.app.reportError(formatRuntimeError(s.r, callErr))
			return ""
		}
		if out.IsNullish() {
			return ""
		}
		return valueToString(s.r, out)
	}
	return valueToString(s.r, childrenVal)
}

func (s *session) getCallbackProp(props *engine.Object, key engine.PropertyKey) *engine.Object {
	v, ok := s.readPropUntracked(props, key)
	if !ok || !engine.IsCallable(v) {
		return nil
	}
	// Callback props are handlers: count them against MaxHandlers.
	// Over the bound the handler is dropped and the error reported
	// (this getter has no error return); the node renders inert
	// instead of accumulating unbounded closures.
	release, err := s.acquireHandler()
	if err != nil {
		s.app.reportError(err)
		return nil
	}
	if s.uiCtx != nil {
		ui.OnCleanup(release)
	}
	return v.AsObject()
}

func (s *session) getStaticString(props *engine.Object, key engine.PropertyKey) string {
	v, ok := s.readPropUntracked(props, key)
	if !ok || v.IsNullish() {
		return ""
	}
	return valueToString(s.r, v)
}

func (s *session) getStaticBool(props *engine.Object, key engine.PropertyKey) (bool, bool) {
	v, ok := s.readPropUntracked(props, key)
	if !ok || v.IsUndefined() || engine.IsCallable(v) {
		return false, false
	}
	return valueToBool(v), true
}

func (s *session) getStaticFloat(props *engine.Object, key engine.PropertyKey) (float64, bool) {
	v, ok := s.readPropUntracked(props, key)
	if !ok || v.IsUndefined() {
		return 0, false
	}
	return valueToFloat64(v)
}

func (s *session) getStaticInt(props *engine.Object, key engine.PropertyKey) (int, bool) {
	v, ok := s.readPropUntracked(props, key)
	if !ok || v.IsUndefined() {
		return 0, false
	}
	return valueToInt(v)
}

func (s *session) getDynamicBool(props *engine.Object, propsVal engine.Value, key engine.PropertyKey) (func() bool, bool) {
	if props == nil {
		return nil, false
	}
	desc, ok := props.GetOwnProperty(key)
	if !ok {
		return nil, false
	}
	if desc.IsAccessorDescriptor() && desc.GetterObject() != nil {
		getter := desc.GetterObject()
		return func() bool {
			v, err := s.callFn(getter, propsVal, nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return false
			}
			return valueToBool(v)
		}, true
	}
	if engine.IsCallable(desc.Value) {
		fn := desc.Value.AsObject()
		return func() bool {
			v, err := s.callFn(fn, engine.Undefined(), nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return false
			}
			return valueToBool(v)
		}, true
	}
	return nil, false
}

func (s *session) getDynamicString(props *engine.Object, propsVal engine.Value, key engine.PropertyKey) (func() string, bool) {
	if props == nil {
		return nil, false
	}
	desc, ok := props.GetOwnProperty(key)
	if !ok {
		return nil, false
	}
	if desc.IsAccessorDescriptor() && desc.GetterObject() != nil {
		getter := desc.GetterObject()
		return func() string {
			v, err := s.callFn(getter, propsVal, nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return ""
			}
			return valueToString(s.r, v)
		}, true
	}
	if engine.IsCallable(desc.Value) {
		fn := desc.Value.AsObject()
		return func() string {
			v, err := s.callFn(fn, engine.Undefined(), nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return ""
			}
			return valueToString(s.r, v)
		}, true
	}
	return nil, false
}

func (s *session) getDynamicFloat(props *engine.Object, propsVal engine.Value, key engine.PropertyKey) (func() float64, bool) {
	if props == nil {
		return nil, false
	}
	desc, ok := props.GetOwnProperty(key)
	if !ok {
		return nil, false
	}
	if desc.IsAccessorDescriptor() && desc.GetterObject() != nil {
		getter := desc.GetterObject()
		return func() float64 {
			v, err := s.callFn(getter, propsVal, nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return 0
			}
			f, _ := valueToFloat64(v)
			return f
		}, true
	}
	if engine.IsCallable(desc.Value) {
		fn := desc.Value.AsObject()
		return func() float64 {
			v, err := s.callFn(fn, engine.Undefined(), nil)
			if err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
				return 0
			}
			f, _ := valueToFloat64(v)
			return f
		}, true
	}
	return nil, false
}

// --- App / Window helpers ---

func (s *session) jsOnShortcut(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	spec := valueToString(r, engine.Arg(args, 0))
	fnVal := engine.Arg(args, 1)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), fmt.Errorf("tsx: onShortcut(%q) requires a callback function", spec)
	}
	mods, key, ok := parseShortcut(spec)
	if !ok {
		return engine.Undefined(), fmt.Errorf("tsx: unknown shortcut %q", spec)
	}
	release, err := s.acquireHandler()
	if err != nil {
		return engine.Undefined(), err
	}
	if s.uiCtx != nil {
		ui.OnCleanup(release)
	}
	fnObj := fnVal.AsObject()
	ui.Shortcut(mods, key, func() {
		if _, err := s.callFn(fnObj, engine.Undefined(), nil); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	})
	return engine.Undefined(), nil
}

func (s *session) jsToast(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	if c := s.uiCtx; c != nil {
		c.Toast(valueToString(r, engine.Arg(args, 0)))
	}
	return engine.Undefined(), nil
}

func (s *session) jsToastAction(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	if c := s.uiCtx; c != nil {
		msg := valueToString(r, engine.Arg(args, 0))
		label := valueToString(r, engine.Arg(args, 1))
		cb := engine.Arg(args, 2)
		var fn func()
		if engine.IsCallable(cb) {
			cbObj := cb.AsObject()
			fn = func() {
				if _, err := s.callFn(cbObj, engine.Undefined(), nil); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			}
		}
		c.ToastAction(msg, label, fn)
	}
	return engine.Undefined(), nil
}

func (s *session) jsOpenURL(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	if c := s.uiCtx; c != nil {
		c.OpenURL(valueToString(r, engine.Arg(args, 0)))
	}
	return engine.Undefined(), nil
}

func (s *session) jsUseTheme(r *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
	c := s.uiCtx
	if c == nil {
		return jsString("light"), nil
	}
	if c.Theme().Dark {
		return jsString("dark"), nil
	}
	return jsString("light"), nil
}

func (s *session) jsSetTheme(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	c := s.uiCtx
	if c == nil {
		return engine.Undefined(), nil
	}
	mode := strings.ToLower(strings.TrimSpace(valueToString(r, engine.Arg(args, 0))))
	switch mode {
	case "dark":
		c.SetTheme(ui.DarkTheme())
	case "light":
		c.SetTheme(ui.LightTheme())
	}
	return engine.Undefined(), nil
}

func (s *session) jsAnnounce(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	if c := s.uiCtx; c != nil {
		c.Announce(valueToString(r, engine.Arg(args, 0)))
	}
	return engine.Undefined(), nil
}

func (s *session) makeKeyEventObj(ev ui.KeyEvent) engine.Value {
	r := s.r
	o := r.NewObjectCap(6)
	o.DefineOwnDataFast(r, r.KeyFromGoString("key"), jsString(keyToName(ev.Key)), attrDefault)
	o.DefineOwnDataFast(r, r.KeyFromGoString("repeat"), engine.Bool(ev.Repeat), attrDefault)
	o.DefineOwnDataFast(r, r.KeyFromGoString("shift"), engine.Bool(ev.Mods&ui.Shift != 0), attrDefault)
	o.DefineOwnDataFast(r, r.KeyFromGoString("ctrl"), engine.Bool(ev.Mods&ui.Ctrl != 0), attrDefault)
	o.DefineOwnDataFast(r, r.KeyFromGoString("alt"), engine.Bool(ev.Mods&ui.Alt != 0), attrDefault)
	o.DefineOwnDataFast(r, r.KeyFromGoString("cmd"), engine.Bool(ev.Mods&ui.Cmd != 0), attrDefault)
	return engine.ObjectValue(o)
}

func parseShortcut(spec string) (ui.Modifiers, ui.Key, bool) {
	parts := strings.Split(spec, "+")
	var mods ui.Modifiers
	var key ui.Key
	for i, raw := range parts {
		p := strings.TrimSpace(raw)
		if i < len(parts)-1 {
			switch strings.ToLower(p) {
			case "cmd", "command", "cmdorctrl", "mod":
				mods |= ui.Cmd
			case "ctrl", "control":
				mods |= ui.Ctrl
			case "shift":
				mods |= ui.Shift
			case "alt", "option", "opt":
				mods |= ui.Alt
			case "super", "meta":
				mods |= ui.Super
			default:
				return 0, 0, false
			}
			continue
		}
		k, ok := nameToKey(p)
		if !ok {
			return 0, 0, false
		}
		key = k
	}
	return mods, key, key != ui.KeyUnknown
}

func nameToKey(name string) (ui.Key, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "enter", "return":
		return ui.KeyEnter, true
	case "escape", "esc":
		return ui.KeyEscape, true
	case "backspace":
		return ui.KeyBackspace, true
	case "tab":
		return ui.KeyTab, true
	case "space", " ":
		return ui.KeySpace, true
	case "delete", "del":
		return ui.KeyDelete, true
	case "insert":
		return ui.KeyInsert, true
	case "home":
		return ui.KeyHome, true
	case "end":
		return ui.KeyEnd, true
	case "pageup":
		return ui.KeyPageUp, true
	case "pagedown":
		return ui.KeyPageDown, true
	case "left", "arrowleft":
		return ui.KeyLeft, true
	case "right", "arrowright":
		return ui.KeyRight, true
	case "up", "arrowup":
		return ui.KeyUp, true
	case "down", "arrowdown":
		return ui.KeyDown, true
	case "minus", "-":
		return ui.KeyMinus, true
	case "equal", "=":
		return ui.KeyEqual, true
	case "comma", ",":
		return ui.KeyComma, true
	case "period", ".":
		return ui.KeyPeriod, true
	case "slash", "/":
		return ui.KeySlash, true
	case "semicolon", ";":
		return ui.KeySemicolon, true
	case "f1":
		return ui.KeyF1, true
	case "f2":
		return ui.KeyF2, true
	case "f3":
		return ui.KeyF3, true
	case "f4":
		return ui.KeyF4, true
	case "f5":
		return ui.KeyF5, true
	case "f6":
		return ui.KeyF6, true
	case "f7":
		return ui.KeyF7, true
	case "f8":
		return ui.KeyF8, true
	case "f9":
		return ui.KeyF9, true
	case "f10":
		return ui.KeyF10, true
	case "f11":
		return ui.KeyF11, true
	case "f12":
		return ui.KeyF12, true
	}
	if len(name) == 1 {
		c := name[0]
		if c >= 'a' && c <= 'z' {
			return ui.KeyA + ui.Key(c-'a'), true
		}
		if c >= 'A' && c <= 'Z' {
			return ui.KeyA + ui.Key(c-'A'), true
		}
		if c >= '0' && c <= '9' {
			return ui.Key0 + ui.Key(c-'0'), true
		}
	}
	return ui.KeyUnknown, false
}

func keyToName(k ui.Key) string {
	switch k {
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyEscape:
		return "Escape"
	case ui.KeyBackspace:
		return "Backspace"
	case ui.KeyTab:
		return "Tab"
	case ui.KeySpace:
		return "Space"
	case ui.KeyDelete:
		return "Delete"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyPageUp:
		return "PageUp"
	case ui.KeyPageDown:
		return "PageDown"
	case ui.KeyLeft:
		return "ArrowLeft"
	case ui.KeyRight:
		return "ArrowRight"
	case ui.KeyUp:
		return "ArrowUp"
	case ui.KeyDown:
		return "ArrowDown"
	}
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('a' + (k - ui.KeyA)))
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0)))
	}
	return ""
}
