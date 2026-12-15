// The ids, vtable slots, flags and codes the Windows code passes to
// Windows, from the SDK headers.

package windows

// The class and interface ids of UI Automation (UIAutomationClient.h) and
// of the shell.
var (
	clsidCUIAutomation  = guid{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	clsidCUIAutomation8 = guid{0xe22ad333, 0xb25f, 0x460c, [8]byte{0x83, 0xd0, 0x05, 0x81, 0x10, 0x73, 0x95, 0xc9}}
	iidIUIAutomation    = guid{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
	iidIUIAutomation2   = guid{0x34723aff, 0x0c9d, 0x49d0, [8]byte{0x98, 0x96, 0x7a, 0xb5, 0x2d, 0xf8, 0xcd, 0x8a}}

	// A shortcut file, read with the shell's own reader.
	clsidShellLink  = guid{0x00021401, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW  = guid{0x000214f9, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile = guid{0x0000010b, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	// The shell's Apps folder, read as shell items.
	iidIShellItem      = guid{0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	iidIEnumShellItems = guid{0x70629033, 0xe363, 0x4a28, [8]byte{0xa5, 0x67, 0x0d, 0xb7, 0x80, 0x06, 0xe6, 0xd7}}
	bhidEnumItems      = guid{0x94f60519, 0x2850, 0x4924, [8]byte{0xaa, 0x5a, 0xd1, 0x5e, 0x84, 0x86, 0x80, 0x39}}

	iidInvokePattern            = guid{0xfb377fbe, 0x8ea6, 0x46d5, [8]byte{0x9c, 0x73, 0x64, 0x99, 0x64, 0x2d, 0x30, 0x59}}
	iidValuePattern             = guid{0xa94cd8b1, 0x0844, 0x4cd6, [8]byte{0x9d, 0x2d, 0x64, 0x05, 0x37, 0xab, 0x39, 0xe9}}
	iidTogglePattern            = guid{0x94cf8058, 0x9b8d, 0x4ab9, [8]byte{0x8b, 0xfd, 0x4c, 0xd0, 0xa3, 0x3c, 0x8c, 0x70}}
	iidRangeValuePattern        = guid{0x59213f4f, 0x7346, 0x49e5, [8]byte{0xb1, 0x20, 0x80, 0x55, 0x59, 0x87, 0xa1, 0x48}}
	iidExpandCollapsePattern    = guid{0x619be086, 0x1f4e, 0x4ee4, [8]byte{0xba, 0xfa, 0x21, 0x01, 0x28, 0x73, 0x87, 0x30}}
	iidSelectionItemPattern     = guid{0xa8efa66a, 0x0fda, 0x421a, [8]byte{0x91, 0x94, 0x38, 0x02, 0x1f, 0x35, 0x78, 0xea}}
	iidLegacyIAccessiblePattern = guid{0x828055ad, 0x355b, 0x4435, [8]byte{0x86, 0xd5, 0x3b, 0x51, 0xc1, 0x4a, 0x9b, 0x1b}}
	iidTextPattern              = guid{0x32eba289, 0x3583, 0x42c9, [8]byte{0x9c, 0x59, 0x3b, 0x6d, 0x9a, 0x1e, 0x9b, 0x6a}}
)

// Vtable slots, counted from 0, with IUnknown's three (QueryInterface,
// AddRef, Release) first.
const (
	slotRelease = 2

	// IUIAutomation
	slotElementFromHandle          = 6
	slotGetFocusedElement          = 8
	slotElementFromPointBuildCache = 11
	slotControlViewWalker          = 14
	slotControlViewCondition       = 18
	slotCreateCacheRequest         = 20
	// IUIAutomation2
	slotPutAutoSetFocus       = 59
	slotPutConnectionTimeout  = 61
	slotPutTransactionTimeout = 63

	// IUIAutomationElement
	slotSetFocus                  = 3
	slotBuildUpdatedCache         = 9
	slotGetCachedPropertyValue    = 12
	slotGetCurrentPatternAs       = 14
	slotGetCachedChildren         = 19
	slotCurrentHasKeyboardFocus   = 26
	slotCurrentIsPassword         = 35
	slotCurrentNativeWindowHandle = 36
	slotCurrentBoundingRect       = 43
	slotCachedControlType         = 53
	slotCachedName                = 55
	slotCachedHasKeyboardFocus    = 58
	slotCachedIsEnabled           = 60
	slotCachedIsPassword          = 67
	slotCachedIsOffscreen         = 70
	slotCachedAriaRole            = 77

	// IUIAutomationTreeWalker
	slotGetParentElementBuildCache = 9

	// IUIAutomationCacheRequest
	slotAddProperty              = 3
	slotPutTreeScope             = 7
	slotPutTreeFilter            = 9
	slotPutAutomationElementMode = 11

	// IUIAutomationElementArray
	slotArrayLength  = 3
	slotArrayElement = 4

	// The control patterns
	slotInvoke              = 3  // InvokePattern.Invoke()
	slotValueSetValue       = 3  // ValuePattern.SetValue(BSTR)
	slotToggle              = 3  // TogglePattern.Toggle()
	slotRangeSetValue       = 3  // RangeValuePattern.SetValue(double)
	slotExpand              = 3  // ExpandCollapsePattern.Expand()
	slotCollapse            = 4  // ExpandCollapsePattern.Collapse()
	slotExpandState         = 5  // ExpandCollapsePattern.get_CurrentExpandCollapseState
	slotSelect              = 3  // SelectionItemPattern.Select()
	slotLegacyDefaultAction = 4  // LegacyIAccessiblePattern.DoDefaultAction()
	slotLegacySetValue      = 5  // LegacyIAccessiblePattern.SetValue(LPCWSTR)
	slotTextDocumentRange   = 7  // TextPattern.get_DocumentRange(IUIAutomationTextRange**)
	slotRangeClone          = 3  // TextRange.Clone(IUIAutomationTextRange**)
	slotRangeGetText        = 12 // TextRange.GetText(int maxLength, BSTR*)
	slotRangeMoveByUnit     = 14 // TextRange.MoveEndpointByUnit(endpoint, unit, int count, int* moved)
	slotRangeMoveByRange    = 15 // TextRange.MoveEndpointByRange(endpoint, IUIAutomationTextRange*, endpoint)
	slotRangeSelect         = 16 // TextRange.Select()

	// IUnknown, IPersistFile and IShellLinkW
	slotQueryInterface        = 0
	slotPersistFileLoad       = 5
	slotShellLinkGetPath      = 3
	slotShellLinkGetArguments = 10

	// IShellItem and IEnumShellItems
	slotShellItemBindToHandler  = 3
	slotShellItemGetDisplayName = 5
	slotEnumShellItemsNext      = 3
)

// A text range's endpoints, and the unit it moves by (TextPatternRangeEndpoint,
// TextUnit).
const (
	endpointStart = 0
	endpointEnd   = 1
	unitCharacter = 0
)

// A cache request's scope (TreeScope_Subtree: the element and everything
// under it; TreeScope_Element: the element alone) and its element mode
// (AutomationElementMode_Full: elements kept live for acting on).
const (
	treeScopeSubtree          = 0x7
	treeScopeElement          = 0x1
	automationElementModeFull = 1
)

// Control pattern ids.
const (
	patternInvoke            = 10000
	patternValue             = 10002
	patternRangeValue        = 10003
	patternExpandCollapse    = 10005
	patternSelectionItem     = 10010
	patternText              = 10014
	patternToggle            = 10015
	patternLegacyIAccessible = 10018
)

// Property ids.
const (
	propControlType          = 30003
	propName                 = 30005
	propHasKeyboardFocus     = 30008
	propIsEnabled            = 30010
	propAutomationID         = 30011
	propClassName            = 30012
	propIsPassword           = 30019
	propIsOffscreen          = 30022
	propFrameworkID          = 30024
	propIsExpandCollapse     = 30028
	propIsGridItem           = 30029
	propIsGrid               = 30030
	propIsInvoke             = 30031
	propIsRangeValue         = 30033
	propIsSelectionItem      = 30036
	propIsTextPattern        = 30040
	propIsToggle             = 30041
	propIsValue              = 30043
	propValueValue           = 30045
	propValueIsReadOnly      = 30046
	propRangeValueValue      = 30047
	propRangeValueIsReadOnly = 30048
	propGridRowCount         = 30062
	propGridColumnCount      = 30063
	propGridItemRow          = 30064
	propGridItemColumn       = 30065
	propExpandCollapseState  = 30070
	propSelectionIsSelected  = 30079
	propToggleState          = 30086
	propIsLegacyIAccessible  = 30090
	propLegacyRole           = 30095
	propLegacyDefaultAction  = 30100
	propAriaRole             = 30101
)

// readProperties are the properties a read of a window caches for every
// element: what a read shows, the roles a page or the older accessibility
// layer gives a table's parts, and a grid's size and a cell's place in it,
// for reading a table.
var readProperties = []int32{
	propControlType, propAriaRole, propLegacyRole, propName, propHasKeyboardFocus, propIsEnabled, propIsPassword, propIsOffscreen,
	propAutomationID, propClassName, propFrameworkID,
	propIsExpandCollapse, propIsInvoke, propIsRangeValue, propIsSelectionItem, propIsToggle, propIsValue,
	propValueValue, propValueIsReadOnly, propRangeValueValue, propRangeValueIsReadOnly, propExpandCollapseState, propIsTextPattern,
	propSelectionIsSelected, propToggleState, propIsLegacyIAccessible, propLegacyDefaultAction,
	propIsGrid, propGridRowCount, propGridColumnCount, propIsGridItem, propGridItemRow, propGridItemColumn,
}

// VARIANT types.
const (
	vtI4   = 3
	vtR8   = 5
	vtBSTR = 8
	vtBool = 11
)

// ToggleState and ExpandCollapseState values.
const (
	toggleOn            = 1
	toggleIndeterminate = 2

	expandCollapsed = 0
	expandExpanded  = 1
	expandPartially = 2
	expandLeaf      = 3
)

// The HRESULTs the backend tells apart.
const (
	hrFalse               = 1
	hrFail                = 0x80004005 // E_FAIL
	hrNoInterface         = 0x80004002
	hrElementNotEnabled   = 0x80040200
	hrElementNotAvailable = 0x80040201
	hrNotSupported        = 0x80040204
	hrInvalidOperation    = 0x80131509
	hrTimeout             = 0x80131505
)

// Input types and flags (winuser.h).
const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseLeftDown   = 0x0002
	mouseLeftUp     = 0x0004
	mouseRightDown  = 0x0008
	mouseRightUp    = 0x0010
	mouseMiddleDown = 0x0020
	mouseMiddleUp   = 0x0040
	mouseMove       = 0x0001
	mouseWheel      = 0x0800
	mouseHWheel     = 0x1000
	wheelDelta      = 120

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyUnicode  = 0x0004
)

// scanShift is the Shift bit of VkKeyScanExW's shift state; any other bit
// is Ctrl, Alt or rarer.
const scanShift = 1

// jabValueInterface is the bit of AccessibleContextInfo's
// AccessibleInterfaces that says an element has a value.
const jabValueInterface = 1

// stgmRead opens a file for reading (STGM_READ).
const stgmRead = 0

// The kinds of a shell item's name (SIGDN): the name a person sees, and the
// app's id within the Apps folder.
const (
	sigdnNormalDisplay         = 0
	sigdnParentRelativeParsing = 0x80018001
)
