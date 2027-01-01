---
type: reference
audience: agent reading this skill asset
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.
> Machine-generated FFFI2 widget-catalogue overview; regenerated from the IDL on every `./generate.sh` run.

# fffi2 API Reference

## Summary

| Name | Type | Identity | Plain Args | Eval Args | Methods | Features |
|------|------|----------|------------|-----------|---------|----------|
| AccessibleList | BuilderFactory | No | 2 | 0 | 0 | Immediate, BlockIterator |
| AccessibleListItem | BuilderFactory | No | 4 | 0 | 0 | Immediate, BlockIterator |
| AccessibleRegion | BuilderFactory | No | 1 | 0 | 0 | Immediate, BlockIterator |
| AddSpace | Procedural | No | 1 | 0 | - | - |
| AllocateUiAtRect | BuilderFactory | No | 4 | 0 | 0 | Immediate, BlockIterator |
| AnimateBoolResponsive | Procedural | No | 2 | 0 | - | - |
| AnimateBoolWithTime | Procedural | No | 3 | 0 | - | - |
| AnimateValueWithTime | Procedural | No | 3 | 0 | - | - |
| Announce | Procedural | No | 2 | 0 | - | - |
| Atoms | BuilderFactory | No | 0 | 0 | 22 | Retained |
| Button | BuilderFactory | Yes | 0 | 1 | 14 | Immediate, Retained |
| CaptureReplay | Procedural | No | 9 | 0 | - | - |
| CaptureUiAvailableRect | Procedural | No | 1 | 0 | - | - |
| CaptureUiClipRect | Procedural | No | 1 | 0 | - | - |
| CaptureUiRect | Procedural | No | 1 | 0 | - | - |
| Checkbox | BuilderFactory | Yes | 2 | 0 | 1 | Immediate |
| CodeView | BuilderFactory | Yes | 0 | 1 | 4 | Immediate, Retained |
| CodeViewJob | BuilderFactory | No | 1 | 0 | 1 | Retained |
| CollapsingHeader | BuilderFactory | Yes | 0 | 1 | 3 | Immediate, Retained, BlockIterator |
| Color | BuilderFactory | No | 0 | 0 | 34 | Retained |
| ComboBox | BuilderFactory | Yes | 0 | 2 | 5 | Immediate, Retained, BlockIterator |
| Console | BuilderFactory | Yes | 2 | 0 | 4 | Immediate |
| ConsoleRelease | BuilderFactory | Yes | 0 | 0 | 0 | Immediate |
| ContextInspectionUi | Procedural | No | 0 | 0 | - | - |
| ContextMenu | BuilderFactory | No | 0 | 0 | 0 | Immediate |
| ContextSendViewPortCommandClose | Procedural | No | 0 | 0 | - | - |
| CopyTextToClipboard | Procedural | No | 1 | 0 | - | - |
| DatePickerButton | BuilderFactory | Yes | 1 | 0 | 7 | Immediate, Retained |
| DateTimePickerButton | BuilderFactory | Yes | 1 | 0 | 7 | Immediate, Retained |
| DockAreaRaw | BuilderFactory | Yes | 7 | 0 | 0 | Immediate |
| DragValueF64 | BuilderFactory | Yes | 1 | 0 | 10 | Immediate, Retained |
| DragValueI64 | BuilderFactory | Yes | 1 | 0 | 10 | Immediate, Retained |
| DragValueU64 | BuilderFactory | Yes | 1 | 0 | 10 | Immediate, Retained |
| EnabledUi | BuilderFactory | No | 1 | 0 | 0 | Immediate, BlockIterator |
| End | Procedural | No | 0 | 0 | - | - |
| EndETable | BuilderFactory | Yes | 4 | 0 | 12 | Immediate |
| EndRow | Procedural | No | 0 | 0 | - | - |
| EtColumn | BuilderFactory | No | 1 | 0 | 3 | Immediate, Retained |
| EtHeaderText | BuilderFactory | No | 1 | 0 | 0 | Immediate, Retained |
| EtRowHeight | BuilderFactory | No | 1 | 0 | 0 | Immediate |
| ExportSvg | Procedural | No | 3 | 0 | - | - |
| ExportSvgWindow | Procedural | Reference | 4 | 0 | - | - |
| FetchCaptureResult | Fetcher | No | 0 | 0 | - | - |
| FetchCommandEnterPressed | Fetcher | No | 0 | 0 | - | - |
| FetchF1KeyPressed | Fetcher | No | 0 | 0 | - | - |
| FetchF2KeyPressed | Fetcher | No | 0 | 0 | - | - |
| FetchF8KeyPressed | Fetcher | No | 0 | 0 | - | - |
| FetchFrameMetrics | Fetcher | No | 0 | 0 | - | - |
| FetchPaintBudget | Fetcher | No | 0 | 0 | - | - |
| FetchPixelsPerPoint | Fetcher | No | 0 | 0 | - | - |
| FetchR10 | Fetcher | No | 0 | 0 | - | - |
| FetchR16ScrollDelta | Fetcher | No | 0 | 0 | - | - |
| FetchR17Modifiers | Fetcher | No | 0 | 0 | - | - |
| FetchR19ZoomDelta | Fetcher | No | 0 | 0 | - | - |
| FetchR20Pointer | Fetcher | No | 0 | 0 | - | - |
| FetchR21UiRects | Fetcher | No | 0 | 0 | - | - |
| FetchR22StarvedTextures | Fetcher | No | 0 | 0 | - | - |
| FetchR23CanvasWheel | Fetcher | No | 0 | 0 | - | - |
| FetchR24CanvasPointers | Fetcher | No | 0 | 0 | - | - |
| FetchR25EtColWidths | Fetcher | No | 0 | 0 | - | - |
| FetchR26KeyCaptures | Fetcher | No | 0 | 0 | - | - |
| FetchR27Windows | Fetcher | No | 0 | 0 | - | - |
| FetchR28TextRects | Fetcher | No | 0 | 0 | - | - |
| FetchR29Console | Fetcher | No | 0 | 0 | - | - |
| FetchR33InputAreas | Fetcher | No | 0 | 0 | - | - |
| FetchR7 | Fetcher | No | 0 | 0 | - | - |
| FetchR9EtPrefetch | Fetcher | No | 0 | 0 | - | - |
| FetchR9F64 | Fetcher | No | 0 | 0 | - | - |
| FetchR9I64 | Fetcher | No | 0 | 0 | - | - |
| FetchR9S | Fetcher | No | 0 | 0 | - | - |
| FetchR9U64 | Fetcher | No | 0 | 0 | - | - |
| FetchShellChords | Fetcher | No | 0 | 0 | - | - |
| FetchVideoCapabilities | Fetcher | No | 0 | 0 | - | - |
| FetchVideoStreamInfo | Fetcher | No | 0 | 0 | - | - |
| Frame | BuilderFactory | Yes | 0 | 0 | 28 | Immediate, Retained, BlockIterator |
| Grid | BuilderFactory | Yes | 0 | 0 | 6 | Immediate, BlockIterator |
| Group | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| GuiZoomZoomMenuButtons | Procedural | No | 0 | 0 | - | - |
| Horizontal | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| HorizontalCentered | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| HorizontalLeftToRight | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| HorizontalTop | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| HorizontalWrapped | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| HoverText | BuilderFactory | No | 1 | 0 | 0 | Immediate, BlockIterator |
| HoverUi | BuilderFactory | No | 0 | 0 | 0 | Immediate |
| Hyperlink | BuilderFactory | No | 1 | 0 | 1 | Immediate, Retained |
| HyperlinkTo | BuilderFactory | No | 2 | 0 | 1 | Immediate, Retained |
| Image | BuilderFactory | Yes | 9 | 0 | 0 | Immediate |
| ImageRelease | BuilderFactory | Yes | 0 | 0 | 0 | Immediate |
| Indent | BuilderFactory | Yes | 0 | 0 | 0 | Immediate, BlockIterator |
| InputArea | BuilderFactory | Yes | 2 | 0 | 0 | Immediate, BlockIterator |
| Label | BuilderFactory | No | 1 | 0 | 4 | Immediate, Retained |
| LabelAtoms | BuilderFactory | No | 0 | 1 | 5 | Immediate, Retained |
| LabelAtomsLinked | BuilderFactory | Yes | 3 | 1 | 4 | Immediate, Retained |
| LabelWidgetText | BuilderFactory | No | 0 | 1 | 0 | Immediate, Retained |
| ListRow | BuilderFactory | Yes | 3 | 0 | 8 | Immediate |
| MeasureText | Procedural | No | 4 | 0 | - | - |
| MeasureTextSize | Procedural | No | 5 | 0 | - | - |
| MemoryResetAreas | Procedural | No | 0 | 0 | - | - |
| MenuBar | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| MenuButton | BuilderFactory | No | 0 | 1 | 0 | BlockIterator |
| MeshScreen | BuilderFactory | Yes | 6 | 0 | 0 | Immediate |
| Modal | BuilderFactory | Yes | 0 | 0 | 0 | Immediate, BlockIterator |
| MoveWindowToTop | Procedural | Reference | 0 | 0 | - | - |
| NewTable | BuilderFactory | Yes | 0 | 0 | 9 | Immediate |
| NewTableColumn | BuilderFactory | No | 0 | 0 | 8 | Immediate, Retained |
| NewTableRowHeight | BuilderFactory | No | 1 | 0 | 0 | Immediate |
| PaintAbsoluteOverlay | Procedural | No | 0 | 0 | - | - |
| PaintArrow | BuilderFactory | No | 6 | 0 | 0 | Immediate |
| PaintCanvas | BuilderFactory | Yes | 2 | 0 | 5 | Immediate, Retained |
| PaintCircleFilled | BuilderFactory | No | 4 | 0 | 0 | Immediate |
| PaintCircleStroke | BuilderFactory | No | 5 | 0 | 0 | Immediate |
| PaintClipPop | BuilderFactory | No | 0 | 0 | 0 | Immediate |
| PaintClipPush | BuilderFactory | No | 4 | 0 | 0 | Immediate |
| PaintCubicBezier | BuilderFactory | No | 10 | 0 | 0 | Immediate |
| PaintDashedLine | BuilderFactory | No | 8 | 0 | 0 | Immediate |
| PaintEllipseFilled | BuilderFactory | No | 5 | 0 | 0 | Immediate |
| PaintEllipseStroke | BuilderFactory | No | 6 | 0 | 0 | Immediate |
| PaintHitCircle | BuilderFactory | Yes | 3 | 0 | 3 | Immediate |
| PaintHitPolygon | BuilderFactory | Yes | 2 | 0 | 3 | Immediate |
| PaintHitRect | BuilderFactory | Yes | 4 | 0 | 3 | Immediate |
| PaintImage | BuilderFactory | No | 9 | 0 | 2 | Immediate |
| PaintLine | BuilderFactory | No | 6 | 0 | 0 | Immediate |
| PaintMarkers | BuilderFactory | No | 6 | 0 | 2 | Immediate |
| PaintPolygonFilled | BuilderFactory | No | 3 | 0 | 2 | Immediate |
| PaintPolyline | BuilderFactory | No | 4 | 0 | 0 | Immediate |
| PaintRectFilled | BuilderFactory | No | 6 | 0 | 0 | Immediate |
| PaintRectStroke | BuilderFactory | No | 7 | 0 | 0 | Immediate |
| PaintRectsFilled | BuilderFactory | No | 5 | 0 | 0 | Immediate |
| PaintSegments | BuilderFactory | No | 6 | 0 | 2 | Immediate |
| PaintSenseRegion | BuilderFactory | Yes | 4 | 0 | 0 | Immediate |
| PaintText | BuilderFactory | No | 7 | 0 | 2 | Immediate |
| PaintTriangles | BuilderFactory | No | 3 | 0 | 1 | Immediate |
| PanelBottom | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| PanelBottomInside | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| PanelCentral | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| PanelCentralInside | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| PanelLeft | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| PanelLeftInside | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| PanelRight | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| PanelRightInside | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| PanelTop | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| PanelTopInside | BuilderFactory | Yes | 0 | 0 | 4 | Immediate, BlockIterator |
| Passthrough | Procedural | Yes | 1 | 0 | - | - |
| PrepareNextFrame | Procedural | No | 0 | 0 | - | - |
| ProgressBar | BuilderFactory | No | 1 | 0 | 7 | Immediate, Retained |
| PushId | BuilderFactory | Yes | 0 | 0 | 0 | Immediate, BlockIterator |
| RadioButton | BuilderFactory | Yes | 1 | 1 | 0 | Immediate |
| RequestFocus | Procedural | No | 1 | 0 | - | - |
| RequestRepaint | Procedural | No | 0 | 0 | - | - |
| RequestRepaintAfter | Procedural | No | 1 | 0 | - | - |
| RequestScreenshot | Procedural | No | 1 | 0 | - | - |
| RequestScreenshotRect | Procedural | No | 5 | 0 | - | - |
| Scope | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| ScrollArea | BuilderFactory | No | 0 | 0 | 6 | Immediate, BlockIterator |
| ScrollToCursor | Procedural | No | 1 | 0 | - | - |
| ScrollingTexture | BuilderFactory | Yes | 9 | 0 | 2 | Immediate |
| ScrollingTextureRelease | BuilderFactory | Yes | 0 | 0 | 0 | Immediate |
| SelectableLabel | BuilderFactory | Yes | 2 | 0 | 0 | Immediate |
| Separator | BuilderFactory | No | 0 | 0 | 5 | Immediate |
| SetAnimationFreeze | Procedural | No | 1 | 0 | - | - |
| SetIdsDensity | Procedural | No | 1 | 0 | - | - |
| SetVideoPipeline | Procedural | No | 1 | 0 | - | - |
| SetWindowCollapsed | Procedural | Reference | 1 | 0 | - | - |
| ShowDebugTools | Procedural | No | 0 | 0 | - | - |
| SliderF64 | BuilderFactory | Yes | 3 | 0 | 19 | Immediate, Retained |
| SliderI64 | BuilderFactory | Yes | 3 | 0 | 19 | Immediate, Retained |
| SliderU64 | BuilderFactory | Yes | 3 | 0 | 19 | Immediate, Retained |
| Spinner | BuilderFactory | No | 0 | 0 | 1 | Immediate |
| StyledSections | BuilderFactory | No | 0 | 0 | 2 | Retained |
| SurrenderFocus | Procedural | No | 1 | 0 | - | - |
| Table | BuilderFactory | Yes | 2 | 0 | 6 | Immediate, Retained |
| TableCellRichText | BuilderFactory | No | 0 | 1 | 0 | Immediate, Retained |
| TableCellText | BuilderFactory | No | 1 | 0 | 0 | Immediate, Retained |
| TableColumn | BuilderFactory | No | 0 | 0 | 10 | Immediate, Retained |
| TableHeaderText | BuilderFactory | No | 1 | 0 | 0 | Immediate, Retained |
| TextEdit | BuilderFactory | Yes | 2 | 0 | 22 | Immediate |
| TimeRangePicker | BuilderFactory | Yes | 2 | 0 | 4 | Immediate, Retained |
| TintedScope | BuilderFactory | Yes | 1 | 0 | 4 | Immediate, Retained, BlockIterator |
| UiClipToMaxRect | Procedural | No | 0 | 0 | - | - |
| UiClipToMaxRectX | Procedural | No | 0 | 0 | - | - |
| UiDisable | Procedural | No | 0 | 0 | - | - |
| UiKeepPlace | Procedural | No | 2 | 0 | - | - |
| UiLowerControls | Procedural | No | 1 | 0 | - | - |
| UiMultiplyOpacity | Procedural | No | 1 | 0 | - | - |
| UiScrollWithDelta | Procedural | No | 2 | 0 | - | - |
| UiSetHeight | Procedural | No | 1 | 0 | - | - |
| UiSetItemSpacing | Procedural | No | 2 | 0 | - | - |
| UiSetMaxHeight | Procedural | No | 1 | 0 | - | - |
| UiSetMaxWidth | Procedural | No | 1 | 0 | - | - |
| UiSetMinHeight | Procedural | No | 1 | 0 | - | - |
| UiSetMinWidth | Procedural | No | 1 | 0 | - | - |
| UiSetMinWidthAvailable | Procedural | No | 0 | 0 | - | - |
| UiSetWidth | Procedural | No | 1 | 0 | - | - |
| UiWithLayout | BuilderFactory | No | 0 | 0 | 10 | BlockIterator |
| Vertical | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| VerticalCentered | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| VerticalCenteredJustified | BuilderFactory | No | 0 | 0 | 0 | Immediate, BlockIterator |
| WarnIfDebugBuild | Procedural | No | 0 | 0 | - | - |
| WidgetText | BuilderFactory | No | 0 | 0 | 1 | Retained |
| WidgetsGlobalThemePreferenceButtons | Procedural | No | 0 | 0 | - | - |
| Window | BuilderFactory | Yes | 0 | 1 | 18 | Immediate, BlockIterator |
| WindowPlace | Procedural | Reference | 4 | 0 | - | - |


## BuilderFactory Nodes

### AccessibleList

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| name | plain | s |
| len | plain | u32 |

#### Return Type

Block

---

### AccessibleListItem

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| key | plain | u64 |
| index | plain | u32 |
| selected | plain | u8 |
| current | plain | b |

#### Return Type

Block

---

### AccessibleRegion

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| name | plain | s |

#### Return Type

Block

---

### AllocateUiAtRect

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| minX | plain | f32 |
| minY | plain | f32 |
| maxX | plain | f32 |
| maxY | plain | f32 |

#### Return Type

Block

---

### Atoms

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Retained

#### Builder Methods

- **Text**(val: s)
- **richText**(val: s) *(unexported)*
- **richTextColored**(val: s, cl: Color32 [@color], bk: Color32 [@color]) *(unexported)*
- **endRichText**() *(unexported)*
- **size**(sz: f32) *(unexported)*
- **extraLetterSpacing**(sp: f32) *(unexported)*
- **lineHeight**(lh: f32) *(unexported)*
- **lineHeightDefault**() *(unexported)*
- **heading**() *(unexported)*
- **monospace**() *(unexported)*
- **code**() *(unexported)*
- **strong**() *(unexported)*
- **bold**() *(unexported)*
- **weak**() *(unexported)*
- **underline**() *(unexported)*
- **strikethrough**() *(unexported)*
- **italics**() *(unexported)*
- **small**() *(unexported)*
- **smallRaised**() *(unexported)*
- **raised**() *(unexported)*
- **textStyleName**(name: s) *(unexported)*
- **ShrinkLast**()

#### Return Type

Atoms

---

### Button

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| atoms | evaluated | Atoms (concrete) |

#### Builder Methods

- **Frame**(val: b)
- **Small**()
- **Wrap**()
- **Truncate**()
- **Extend**()
- **Selected**(selected: b)
- **FrameWhenInactive**(val: b)
- **ReserveFrame**()
- **Fill**(col: Color32 [@color])
- **RightText**(text: s)
- **ShortcutText**(text: s)
- **kind**(ki: u8) *(unexported)*
- **HoverText**(text: s)
- **AccessibleName**(name: s)

#### Return Type

Button

---

### Checkbox

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| checked | plain | b |
| text | plain | s |

#### Builder Methods

- **Indeterminate**(indeterminate: b)

#### Return Type

Checkbox

---

### CodeView

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| job | evaluated | CodeViewJob (concrete) |

#### Builder Methods

- **Selectable**(val: b)
- **Wrap**()
- **Truncate**()
- **Extend**()

#### Return Type

CodeView

---

### CodeViewJob

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |

#### Builder Methods

- **Section**(byteStart: u32, byteStop: u32, col: Color32 [@color])

#### Return Type

CodeViewJob

---

### CollapsingHeader

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| label | evaluated | WidgetText (concrete) |

#### Builder Methods

- **DefaultOpen**(val: b)
- **Open**(val: b)
- **Close**(val: b)

#### Return Type

Block

---

### Color

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Retained

#### Builder Methods

- **FromRgb**(rv: u8, gv: u8, bv: u8)
- **FromRgbaUnmultiplied**(rv: u8, gv: u8, bv: u8, av: u8)
- **FromRgbaPremultiplied**(rv: u8, gv: u8, bv: u8, av: u8)
- **FromGray**(lv: u8)
- **FromBlackAlpha**(av: u8)
- **GammaMultiplyU8**(factor: u8)
- **GammaMultiplyF32**(factor: f32)
- **LinearMultiplyF32**(factor: f32)
- **ToOpaque**()
- **ColorTransparent**()
- **ColorBlack**()
- **ColorDarkGray**()
- **ColorGray**()
- **ColorLightGray**()
- **ColorWhite**()
- **ColorBrown**()
- **ColorDarkRed**()
- **ColorLightRed**()
- **ColorCyan**()
- **ColorMagenta**()
- **ColorYellow**()
- **ColorOrange**()
- **ColorLightYellow**()
- **ColorKhaki**()
- **ColorDarkGreen**()
- **ColorGreen**()
- **ColorLightGreen**()
- **ColorDarkBlue**()
- **ColorBlue**()
- **ColorLightBlue**()
- **ColorPurple**()
- **ColorGold**()
- **ColorDebugColor**()
- **ColorPlaceholder**()

#### Return Type

Color32

---

### ComboBox

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| label | evaluated | WidgetText (concrete) |
| selectedText | evaluated | WidgetText (concrete) |

#### Builder Methods

- **Width**(width: f32)
- **Height**(height: f32)
- **Wrap**()
- **Truncate**()
- **AccessibleName**(name: s)

#### Return Type

Block

---

### Console

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| offset | plain | u64 |
| feed | plain | u8h |

#### Builder Methods

- **HistoryBytes**(hb: u32)
- **Size**(wd: f32, ht: f32)
- **FontSize**(fs: f32)
- **Grid**(cols: u16, rows: u16)

#### Return Type

Console

---

### ConsoleRelease

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Return Type

Console

---

### ContextMenu

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Deferred Block Maps

- **Menu** — keys: (u32)
- **Target** — keys: (u32)

#### Return Type

ContextMenuDummy

---

### DatePickerButton

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| packedYmd | plain | u64 |

#### Builder Methods

- **Format**(format: s)
- **HighlightWeekends**(enabled: b)
- **ShowIcon**(enabled: b)
- **Calendar**(enabled: b)
- **CalendarWeek**(enabled: b)
- **StartEndYears**(startYear: i16, endYear: i16)
- **Arrows**(enabled: b)

#### Return Type

DatePickerButton

---

### DateTimePickerButton

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| packedEpochMs | plain | u64 |

#### Builder Methods

- **Format**(format: s)
- **HighlightWeekends**(enabled: b)
- **ShowIcon**(enabled: b)
- **Calendar**(enabled: b)
- **CalendarWeek**(enabled: b)
- **StartEndYears**(startYear: i16, endYear: i16)
- **Arrows**(enabled: b)

#### Return Type

DateTimePickerButton

---

### DockAreaRaw

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| tabIds | plain | u64h |
| tabTitles | plain | sh |
| initialLayout | plain | u8h |
| noScrollTabIds | plain | u64h |
| activateTabId | plain | u64 |
| closableTabIds | plain | u64h |
| bareTabIds | plain | u64h |

#### Deferred Block Maps

- **TabBody** — keys: (u64)

#### Return Type

DockAreaDummy

---

### DragValueF64

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| val | plain | f64 |

#### Builder Methods

- **Speed**(speed: f64)
- **Prefix**(prefix: s)
- **Suffix**(suffix: s)
- **MinDecimals**(digits: u32)
- **MaxDecimals**(digits: u32)
- **FixedDecimals**(digits: u32)
- **Binary**(minWidth: u32, twosComplement: b)
- **Octal**(minWidth: u32, twosComplement: b)
- **Hexadecimal**(minWidth: u32, twosComplement: b, upper: b)
- **UpdateWhileEditing**(update: b)

#### Return Type

DragValue

---

### DragValueI64

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| val | plain | i64 |

#### Builder Methods

- **Speed**(speed: f64)
- **Prefix**(prefix: s)
- **Suffix**(suffix: s)
- **MinDecimals**(digits: u32)
- **MaxDecimals**(digits: u32)
- **FixedDecimals**(digits: u32)
- **Binary**(minWidth: u32, twosComplement: b)
- **Octal**(minWidth: u32, twosComplement: b)
- **Hexadecimal**(minWidth: u32, twosComplement: b, upper: b)
- **UpdateWhileEditing**(update: b)

#### Return Type

DragValue

---

### DragValueU64

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| val | plain | u64 |

#### Builder Methods

- **Speed**(speed: f64)
- **Prefix**(prefix: s)
- **Suffix**(suffix: s)
- **MinDecimals**(digits: u32)
- **MaxDecimals**(digits: u32)
- **FixedDecimals**(digits: u32)
- **Binary**(minWidth: u32, twosComplement: b)
- **Octal**(minWidth: u32, twosComplement: b)
- **Hexadecimal**(minWidth: u32, twosComplement: b, upper: b)
- **UpdateWhileEditing**(update: b)

#### Return Type

DragValue

---

### EnabledUi

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| enabled | plain | b |

#### Return Type

Block

---

### EndETable

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| numRows | plain | u64 |
| defaultRowHeight | plain | f32 |
| numStickyHeaders | plain | u32 |
| numStickyCols | plain | u32 |

#### Builder Methods

- **ScrollToRow**(row: u64, align: u8)
- **ScrollToColumn**(col: u32, align: u8)
- **ScrollToRows**(rowBegin: u64, rowEnd: u64, align: u8)
- **ScrollToColumns**(colBegin: u32, colEnd: u32, align: u8)
- **AutoSizeMode**(mode: u8)
- **Striped**(val: b)
- **SelectedRow**(row: u64)
- **BareRow**(row: u64)
- **MaxHeight**(height: f32)
- **FillPane**(val: b)
- **ApplyWidths**(epoch: u32)
- **FooterHeight**(height: f32)

#### Deferred Block Maps

- **Cells** — keys: (u64, u32)
- **Headers** — keys: (u32, u32)
- **Rows** — keys: (u64)
- **Footers** — keys: (u32)

#### Return Type

EtDummy

---

### EtColumn

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| currentWidth | plain | f32 |

#### Builder Methods

- **Resizable**(val: b)
- **RangeMinMax**(min: f32, max: f32)
- **AutoSizeThisFrame**(val: b)

#### Return Type

EtColumn

---

### EtHeaderText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |

#### Return Type

EtHeaderText

---

### EtRowHeight

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| height | plain | f32 |

#### Return Type

EtHeaderText

---

### Frame

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained, BlockIterator

#### Builder Methods

- **InnerMargin**(val: f32)
- **OuterMargin**(val: f32)
- **CornerRadius**(val: f32)
- **InnerMarginSides**(left: f32, right: f32, top: f32, bottom: f32)
- **OuterMarginSides**(left: f32, right: f32, top: f32, bottom: f32)
- **CornerRadiusSides**(nw: u8, ne: u8, sw: u8, se: u8)
- **Fill**(col: Color32 [@color])
- **Stroke**(width: f32, col: Color32 [@color])
- **Shadow**(offsetX: f32, offsetY: f32, blur: u8, spread: u8, col: Color32 [@color])
- **MultiplyWithOpacity**(val: f32)
- **SenseClick**()
- **SenseDrag**()
- **Focusable**()
- **CaptureKeys**(mask: u64)
- **CaptureKeyChords**(mask: u64, mods: u8)
- **CaptureKeyEdges**()
- **HoverCursorPointer**()
- **EdgeBarLeft**(width: f32, col: Color32 [@color])
- **FillBarLeft**(width: f32, col: Color32 [@color])
- **OnLine**()
- **PresetGroup**()
- **PresetWindow**()
- **PresetPopup**()
- **PresetMenu**()
- **PresetCanvas**()
- **PresetDarkCanvas**()
- **PresetSideTopPanel**()
- **PresetCentralPanel**()

#### Return Type

Block

---

### Grid

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **NumColumns**(val: u32)
- **Striped**(val: b)
- **MinColWidth**(val: f32)
- **MinRowHeight**(val: f32)
- **MaxColWidth**(val: f32)
- **StartRow**(val: u64)

#### Return Type

Block

---

### Group

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### Horizontal

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### HorizontalCentered

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### HorizontalLeftToRight

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### HorizontalTop

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### HorizontalWrapped

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### HoverText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |

#### Return Type

Block

---

### HoverUi

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Deferred Block Maps

- **Tip** — keys: (u32)
- **Target** — keys: (u32)

#### Return Type

HoverUiDummy

---

### Hyperlink

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| url | plain | s |

#### Builder Methods

- **OpenInNewTab**(enabled: b)

#### Return Type

Hyperlink

---

### HyperlinkTo

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| label | plain | s |
| url | plain | s |

#### Builder Methods

- **OpenInNewTab**(enabled: b)

#### Return Type

Hyperlink

---

### Image

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| widthPx | plain | u32 |
| heightPx | plain | u32 |
| contentVersion | plain | u64 |
| fit | plain | u8 |
| fixedW | plain | u32 |
| fixedH | plain | u32 |
| filter | plain | u8 |
| tintRgba | plain | u32 |
| pixels | plain | u32h |

#### Return Type

Image

---

### ImageRelease

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Return Type

Image

---

### Indent

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### InputArea

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| name | plain | s |
| cursor | plain | u32 |

---

### Label

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |

#### Builder Methods

- **Selectable**(val: b)
- **Wrap**()
- **Truncate**()
- **Extend**()

#### Return Type

Label

---

### LabelAtoms

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| atoms | evaluated | Atoms (concrete) |

#### Builder Methods

- **Selectable**(val: b)
- **Wrap**()
- **Truncate**()
- **Extend**()
- **AccessibleName**(name: s)

#### Return Type

Label

---

### LabelAtomsLinked

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| linkAtoms | plain | u32h |
| linkUrls | plain | sh |
| linkOpen | plain | u8h |
| atoms | evaluated | Atoms (concrete) |

#### Builder Methods

- **Selectable**(val: b)
- **Wrap**()
- **SelectionColumn**()
- **LinkTips**(tips: sh)

#### Return Type

LabelLinked

---

### LabelWidgetText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| widgetText | evaluated | WidgetText (concrete) |

#### Return Type

Label

---

### ListRow

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| label | plain | s |
| marked | plain | b |
| padY | plain | f32 |

#### Builder Methods

- **Icon**(glyph: s)
- **State**(text: s, tone: u8)
- **Right**(text: s)
- **Below**(text: s)
- **Open**(open: b)
- **Indent**(level: u32)
- **Tip**(text: s)
- **AccessibleName**(name: s)

#### Return Type

ListRow

---

### MenuBar

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### MenuButton

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| atoms | evaluated | Atoms (concrete) |

#### Return Type

Block

---

### MeshScreen

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| widthPt | plain | f32 |
| heightPt | plain | f32 |
| baseRevision | plain | u64 |
| revision | plain | u64 |
| opacity | plain | f32 |
| data | plain | u8h |

#### Return Type

MeshScreen

---

### Modal

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### NewTable

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Builder Methods

- **Striped**(val: b)
- **Vscroll**(val: b)
- **MinScrolledHeight**(val: f32)
- **MaxScrollHeight**(val: f32)
- **ScrollToRow**(row: u64)
- **HeaderHeight**(val: f32)
- **ApplyWidths**(epoch: u32)
- **AutoShrink**(horiz: b, vert: b)
- **CellsCenteredVertically**(val: b)

#### Deferred Block Maps

- **Headers** — keys: (u32, u32)
- **Rows** — keys: (u64, u32)

#### Return Type

NewTableDummy

---

### NewTableColumn

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Builder Methods

- **Auto**()
- **Exact**(width: f32)
- **Initial**(width: f32)
- **Remainder**()
- **AtLeast**(minWidth: f32)
- **AtMost**(maxWidth: f32)
- **Resizable**(val: b)
- **ClipContents**(val: b)

#### Return Type

NewTableColumn

---

### NewTableRowHeight

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| height | plain | f32 |

#### Return Type

NewTableHeight

---

### PaintArrow

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| ox | plain | f32 |
| oy | plain | f32 |
| dx | plain | f32 |
| dy | plain | f32 |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintCanvas

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| canvasWidth | plain | f32 |
| canvasHeight | plain | f32 |

#### Builder Methods

- **Background**(col: u32 [@color])
- **Opacity**(op: f32)
- **Sense**(click: b, drag: b, hover: b)
- **CaptureZoom**()
- **CaptureScroll**()

#### Return Type

PaintCanvas

---

### PaintCircleFilled

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| cx | plain | f32 |
| cy | plain | f32 |
| radius | plain | f32 |
| col | plain | u32 [@color] |

#### Return Type

PaintCmd

---

### PaintCircleStroke

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| cx | plain | f32 |
| cy | plain | f32 |
| radius | plain | f32 |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintClipPop

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Return Type

PaintCmd

---

### PaintClipPush

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| minX | plain | f32 |
| minY | plain | f32 |
| maxX | plain | f32 |
| maxY | plain | f32 |

#### Return Type

PaintCmd

---

### PaintCubicBezier

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| startX | plain | f32 |
| startY | plain | f32 |
| cp1x | plain | f32 |
| cp1y | plain | f32 |
| cp2x | plain | f32 |
| cp2y | plain | f32 |
| endX | plain | f32 |
| endY | plain | f32 |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintDashedLine

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| fromX | plain | f32 |
| fromY | plain | f32 |
| toX | plain | f32 |
| toY | plain | f32 |
| dashLen | plain | f32 |
| gapLen | plain | f32 |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintEllipseFilled

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| cx | plain | f32 |
| cy | plain | f32 |
| rx | plain | f32 |
| ry | plain | f32 |
| col | plain | u32 [@color] |

#### Return Type

PaintCmd

---

### PaintEllipseStroke

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| cx | plain | f32 |
| cy | plain | f32 |
| rx | plain | f32 |
| ry | plain | f32 |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintHitCircle

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| cx | plain | f32 |
| cy | plain | f32 |
| radius | plain | f32 |

#### Builder Methods

- **Label**(tx: s)
- **Tooltip**(tx: s)
- **Focusable**()

#### Deferred Block Maps

- **Tip** — keys: (u32)

#### Return Type

PaintCmd

---

### PaintHitPolygon

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| xs | plain | f32h |
| ys | plain | f32h |

#### Builder Methods

- **Label**(tx: s)
- **Tooltip**(tx: s)
- **Focusable**()

#### Deferred Block Maps

- **Tip** — keys: (u32)

#### Return Type

PaintCmd

---

### PaintHitRect

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| minX | plain | f32 |
| minY | plain | f32 |
| maxX | plain | f32 |
| maxY | plain | f32 |

#### Builder Methods

- **Label**(tx: s)
- **Tooltip**(tx: s)
- **Focusable**()

#### Deferred Block Maps

- **Tip** — keys: (u32)

#### Return Type

PaintCmd

---

### PaintImage

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| imageId | plain | u64 |
| minX | plain | f32 |
| minY | plain | f32 |
| maxX | plain | f32 |
| maxY | plain | f32 |
| widthPx | plain | u32 |
| heightPx | plain | u32 |
| contentVersion | plain | u64 |
| pixels | plain | u32h |

#### Builder Methods

- **Opacity**(op: f32)
- **Nearest**(on: b)

#### Return Type

PaintCmd

---

### PaintLine

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| fromX | plain | f32 |
| fromY | plain | f32 |
| toX | plain | f32 |
| toY | plain | f32 |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintMarkers

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| xs | plain | f32h |
| ys | plain | f32h |
| shape | plain | u8 |
| radius | plain | f32 |
| col | plain | u32 [@color] |
| weight | plain | f32 |

#### Builder Methods

- **Mesh**()
- **Outline**(oc: u32 [@color], ow: f32)

#### Return Type

PaintCmd

---

### PaintPolygonFilled

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| xs | plain | f32h |
| ys | plain | f32h |
| col | plain | u32 [@color] |

#### Builder Methods

- **Concave**()
- **Stroke**(sc: u32 [@color], sw: f32)

#### Return Type

PaintCmd

---

### PaintPolyline

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| xs | plain | f32h |
| ys | plain | f32h |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintRectFilled

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| minX | plain | f32 |
| minY | plain | f32 |
| maxX | plain | f32 |
| maxY | plain | f32 |
| rounding | plain | f32 |
| col | plain | u32 [@color] |

#### Return Type

PaintCmd

---

### PaintRectStroke

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| minX | plain | f32 |
| minY | plain | f32 |
| maxX | plain | f32 |
| maxY | plain | f32 |
| rounding | plain | f32 |
| col | plain | u32 [@color] |
| strokeWidth | plain | f32 |

#### Return Type

PaintCmd

---

### PaintRectsFilled

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| minXs | plain | f32h |
| minYs | plain | f32h |
| maxXs | plain | f32h |
| maxYs | plain | f32h |
| cols | plain | u32h [@colors] |

#### Return Type

PaintCmd

---

### PaintSegments

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| x0s | plain | f32h |
| y0s | plain | f32h |
| x1s | plain | f32h |
| y1s | plain | f32h |
| cols | plain | u32h [@colors] |
| strokeWidth | plain | f32 |

#### Builder Methods

- **Tessellated**()
- **Feathered**()

#### Return Type

PaintCmd

---

### PaintSenseRegion

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| px | plain | f32 |
| py | plain | f32 |
| sw | plain | f32 |
| sh | plain | f32 |

#### Return Type

PaintCmd

---

### PaintText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| px | plain | f32 |
| py | plain | f32 |
| anchorH | plain | u8 |
| anchorV | plain | u8 |
| text | plain | s |
| fontSize | plain | f32 |
| col | plain | u32 [@color] |

#### Builder Methods

- **Monospace**()
- **Angle**(radians: f32)

#### Return Type

PaintCmd

---

### PaintTriangles

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| xs | plain | f32h |
| ys | plain | f32h |
| cols | plain | u32h [@colors] |

#### Builder Methods

- **Feathered**()

#### Return Type

PaintCmd

---

### PanelBottom

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### PanelBottomInside

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### PanelCentral

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### PanelCentralInside

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### PanelLeft

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### PanelLeftInside

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### PanelRight

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### PanelRightInside

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### PanelTop

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### PanelTopInside

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Resizable**(val: b)
- **DefaultSize**(val: f32)
- **MaxSize**(val: f32)
- **ExactSize**(val: f32)

#### Return Type

Block

---

### ProgressBar

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| progress | plain | f32 |

#### Builder Methods

- **Text**(text: s)
- **Animate**(enabled: b)
- **ShowPercentage**()
- **DesiredWidth**(width: f32)
- **DesiredHeight**(height: f32)
- **CornerRadius**(radius: u8)
- **Fill**(col: Color32 [@color])

#### Return Type

ProgressBar

---

### PushId

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### RadioButton

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| checked | plain | b |
| atoms | evaluated | Atoms (concrete) |

#### Return Type

Checkbox

---

### Scope

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### ScrollArea

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Builder Methods

- **Hscroll**(val: b)
- **Vscroll**(val: b)
- **Animated**(val: b)
- **AutoShrink**(horiz: b, vert: b)
- **MaxHeight**(height: f32)
- **MinScrolledHeight**(height: f32)

#### Return Type

Block

---

### ScrollingTexture

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| widthSlots | plain | u32 |
| heightSlots | plain | u32 |
| orientation | plain | u8 |
| filter | plain | u8 |
| head | plain | u32 |
| newCount | plain | u32 |
| newColumns | plain | u32h |
| displayWidthPx | plain | f32 |
| displayHeightPx | plain | f32 |

#### Builder Methods

- **CaptureZoom**()
- **CaptureScroll**()

#### Return Type

ScrollingTexture

---

### ScrollingTextureRelease

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Return Type

ScrollingTexture

---

### SelectableLabel

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| checked | plain | b |
| text | plain | s |

#### Return Type

SelectableLabel

---

### Separator

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Builder Methods

- **Horizontal**()
- **Vertical**()
- **Spacing**(spacing: f32)
- **Grow**(extra: f32)
- **Shrink**(shrink: f32)

#### Return Type

Widget

---

### SliderF64

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| val | plain | f64 |
| rangeBeginIncl | plain | f64 |
| rangeEndIncl | plain | f64 |

#### Builder Methods

- **ShowValue**(enabled: b)
- **Prefix**(prefix: s)
- **Suffix**(suffix: s)
- **Text**(text: s)
- **Vertical**()
- **Logarithmic**(enabled: b)
- **SmallestPositive**(smallestNum: f64)
- **LargestFinite**(largestNum: f64)
- **SmartAim**(enabled: b)
- **DragValueSpeed**(speed: f64)
- **MinDecimals**(digits: u32)
- **MaxDecimals**(digits: u32)
- **FixedDecimals**(digits: u32)
- **TrailingFill**(enabled: b)
- **Binary**(minWidth: u32, twosComplement: b)
- **Octal**(minWidth: u32, twosComplement: b)
- **Hexadecimal**(minWidth: u32, twosComplement: b, upper: b)
- **Integer**()
- **UpdateWhileEditing**(update: b)

#### Return Type

Slider

---

### SliderI64

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| val | plain | i64 |
| rangeBeginIncl | plain | i64 |
| rangeEndIncl | plain | i64 |

#### Builder Methods

- **ShowValue**(enabled: b)
- **Prefix**(prefix: s)
- **Suffix**(suffix: s)
- **Text**(text: s)
- **Vertical**()
- **Logarithmic**(enabled: b)
- **SmallestPositive**(smallestNum: f64)
- **LargestFinite**(largestNum: f64)
- **SmartAim**(enabled: b)
- **DragValueSpeed**(speed: f64)
- **MinDecimals**(digits: u32)
- **MaxDecimals**(digits: u32)
- **FixedDecimals**(digits: u32)
- **TrailingFill**(enabled: b)
- **Binary**(minWidth: u32, twosComplement: b)
- **Octal**(minWidth: u32, twosComplement: b)
- **Hexadecimal**(minWidth: u32, twosComplement: b, upper: b)
- **Integer**()
- **UpdateWhileEditing**(update: b)

#### Return Type

Slider

---

### SliderU64

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| val | plain | u64 |
| rangeBeginIncl | plain | u64 |
| rangeEndIncl | plain | u64 |

#### Builder Methods

- **ShowValue**(enabled: b)
- **Prefix**(prefix: s)
- **Suffix**(suffix: s)
- **Text**(text: s)
- **Vertical**()
- **Logarithmic**(enabled: b)
- **SmallestPositive**(smallestNum: f64)
- **LargestFinite**(largestNum: f64)
- **SmartAim**(enabled: b)
- **DragValueSpeed**(speed: f64)
- **MinDecimals**(digits: u32)
- **MaxDecimals**(digits: u32)
- **FixedDecimals**(digits: u32)
- **TrailingFill**(enabled: b)
- **Binary**(minWidth: u32, twosComplement: b)
- **Octal**(minWidth: u32, twosComplement: b)
- **Hexadecimal**(minWidth: u32, twosComplement: b, upper: b)
- **Integer**()
- **UpdateWhileEditing**(update: b)

#### Return Type

Slider

---

### Spinner

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate

#### Builder Methods

- **Size**(size: f32)

#### Return Type

Spinner

---

### StyledSections

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Retained

#### Builder Methods

- **Section**(byteStart: u32, byteStop: u32, flags: u32, col: Color32 [@color])
- **SectionFont**(byteStart: u32, byteStop: u32, family: u32, size: f32)

#### Return Type

StyledSections

---

### Table

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| rowHeight | plain | f32 |
| numRows | plain | u64 |

#### Builder Methods

- **Striped**(val: b)
- **Vscroll**(val: b)
- **ScrollToRow**(row: u64)
- **MinScrolledHeight**(val: f32)
- **MaxScrollHeight**(val: f32)
- **ApplyWidths**(epoch: u32)

#### Return Type

Block

---

### TableCellRichText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| widgetText | evaluated | WidgetText (concrete) |

#### Return Type

TableCell

---

### TableCellText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |

#### Return Type

TableCell

---

### TableColumn

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Builder Methods

- **Auto**()
- **Exact**(width: f32)
- **Initial**(width: f32)
- **Remainder**()
- **AtLeast**(minWidth: f32)
- **AtMost**(maxWidth: f32)
- **Resizable**(val: b)
- **ClipContents**(val: b)
- **AlignCenter**()
- **AlignRight**()

#### Return Type

TableColumn

---

### TableHeaderText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |

#### Return Type

TableHeaderText

---

### TextEdit

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |
| multiline | plain | b |

#### Builder Methods

- **CodeEditor**()
- **Frame**(frame: b)
- **HintText**(hint: s)
- **AccessibleName**(name: s)
- **Password**(password: b)
- **Interactive**(interactive: b)
- **DesiredWidth**(width: f32)
- **DesiredRows**(rows: u32)
- **LockFocus**(lock: b)
- **CursorAtEnd**(val: b)
- **ClipText**(val: b)
- **CharLimit**(chars: u32)
- **InsertAtCursor**(snippet: s)
- **HighlightJob**(job: CodeViewJob)
- **SectionStyled**(styled: StyledSections)
- **NoWrapLayout**()
- **ReportCursor**()
- **ReportCursorRects**()
- **SetCursor**(sel: u64, focus: b)
- **CaptureTab**()
- **CaptureKeys**(mask: u64)
- **CaptureKeyChords**(mask: u64, mods: u8)

#### Return Type

TextEdit

---

### TimeRangePicker

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| fromInitial | plain | s |
| toInitial | plain | s |

#### Builder Methods

- **AddPreset**(label: s, fromSql: s, toSql: s)
- **Tz**(zone: s)
- **RefreshInterval**(intervalMs: u32)
- **EvaluatedBounds**(fromMs: i64, toMs: i64)

#### Return Type

TimeRangePicker

---

### TintedScope

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, Retained, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| col | plain | u32 [@color] |

#### Builder Methods

- **SenseClick**()
- **Stroke**(width: f32, strokeCol: u32 [@color])
- **OuterMargin**(width: f32)
- **InnerMargin**(width: f32)

#### Return Type

Block

---

### UiWithLayout

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** BlockIterator

#### Builder Methods

- **MainDirLeftToRight**()
- **MainDirRightToLeft**()
- **MainDirTopDown**()
- **MainDirBottomUp**()
- **MainWrap**(wrap: b)
- **MainJustify**(justify: b)
- **CrossAlignMin**()
- **CrossAlignCenter**()
- **CrossAlignMax**()
- **CrossJustify**(justify: b)

#### Return Type

Block

---

### Vertical

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### VerticalCentered

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### VerticalCenteredJustified

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Immediate, BlockIterator

#### Return Type

Block

---

### WidgetText

- **Type:** BuilderFactory
- **Identity:** No
- **Features:** Retained

#### Builder Methods

- **Text**(val: s)

#### Return Type

WidgetText

---

### Window

- **Type:** BuilderFactory
- **Identity:** Yes
- **Features:** Immediate, BlockIterator

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| label | evaluated | WidgetText (concrete) |

#### Builder Methods

- **DefaultOpen**(val: b)
- **Enabled**(val: b)
- **Interactable**(val: b)
- **Movable**(val: b)
- **Resizable**(val: b)
- **Collapsible**(val: b)
- **TitleBar**(val: b)
- **DefaultWidth**(width: f32)
- **DefaultHeight**(height: f32)
- **DefaultSize**(width: f32, height: f32)
- **DefaultPos**(posX: f32, posY: f32)
- **MinWidth**(width: f32)
- **MinHeight**(height: f32)
- **AlwaysOnTop**(val: b)
- **OpenBound**(bindingId: u64)
- **DragFromTitleBar**(val: b)
- **Maximized**(val: b)
- **OfShell**(val: b)

#### Return Type

Block

---

## Procedural Nodes

### AddSpace

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| amount | plain | f32 |

---

### AnimateBoolResponsive

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| animId | plain | u64 |
| target | plain | b |

---

### AnimateBoolWithTime

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| animId | plain | u64 |
| target | plain | b |
| durSecs | plain | f32 |

---

### AnimateValueWithTime

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| animId | plain | u64 |
| target | plain | f32 |
| durSecs | plain | f32 |

---

### Announce

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |
| assertive | plain | b |

---

### CaptureReplay

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| requestId | plain | u64 |
| format | plain | u8 |
| stream | plain | u8h |
| widthPt | plain | f32 |
| heightPt | plain | f32 |
| bgRgba | plain | u32 |
| embedFonts | plain | b |
| fitContent | plain | b |
| idPrefix | plain | s |

---

### CaptureUiAvailableRect

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| seq | plain | u64 |

---

### CaptureUiClipRect

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| seq | plain | u64 |

---

### CaptureUiRect

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| seq | plain | u64 |

---

### ContextInspectionUi

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### ContextSendViewPortCommandClose

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

---

### CopyTextToClipboard

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| text | plain | s |

---

### End

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### EndRow

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### ExportSvg

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| path | plain | s |
| embedFonts | plain | b |
| bgRgba | plain | u32 |

---

### ExportSvgWindow

- **Type:** Procedural
- **Identity:** Reference
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| path | plain | s |
| embedFonts | plain | b |
| mode | plain | u8 |
| bgRgba | plain | u32 |

---

### GuiZoomZoomMenuButtons

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### MeasureText

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| measureId | plain | u64 |
| text | plain | s |
| fontSize | plain | f32 |
| monospace | plain | b |

---

### MeasureTextSize

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| widthMeasureId | plain | u64 |
| heightMeasureId | plain | u64 |
| text | plain | s |
| fontSize | plain | f32 |
| monospace | plain | b |

---

### MemoryResetAreas

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### MoveWindowToTop

- **Type:** Procedural
- **Identity:** Reference
- **Effect:** local

---

### PaintAbsoluteOverlay

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### Passthrough

- **Type:** Procedural
- **Identity:** Yes
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| input | plain | u64 |

---

### PrepareNextFrame

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

---

### RequestFocus

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| id | plain | u64 |

---

### RequestRepaint

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### RequestRepaintAfter

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| durSecs | plain | f64 |

---

### RequestScreenshot

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| path | plain | s |

---

### RequestScreenshotRect

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| path | plain | s |
| rectX | plain | f32 |
| rectY | plain | f32 |
| rectW | plain | f32 |
| rectH | plain | f32 |

---

### ScrollToCursor

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| align | plain | u8 |

---

### SetAnimationFreeze

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| freeze | plain | b |

---

### SetIdsDensity

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| density | plain | u32 |

---

### SetVideoPipeline

- **Type:** Procedural
- **Identity:** No
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| codec | plain | u32 |

---

### SetWindowCollapsed

- **Type:** Procedural
- **Identity:** Reference
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| collapsed | plain | b |

---

### ShowDebugTools

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### SurrenderFocus

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| id | plain | u64 |

---

### UiClipToMaxRect

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### UiClipToMaxRectX

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### UiDisable

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### UiKeepPlace

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| slot | plain | u64 |
| keep | plain | b |

---

### UiLowerControls

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| dy | plain | f32 |

---

### UiMultiplyOpacity

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| factor | plain | f32 |

---

### UiScrollWithDelta

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| dx | plain | f32 |
| dy | plain | f32 |

---

### UiSetHeight

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| height | plain | f32 |

---

### UiSetItemSpacing

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| sx | plain | f32 |
| sy | plain | f32 |

---

### UiSetMaxHeight

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| height | plain | f32 |

---

### UiSetMaxWidth

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| width | plain | f32 |

---

### UiSetMinHeight

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| height | plain | f32 |

---

### UiSetMinWidth

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| width | plain | f32 |

---

### UiSetMinWidthAvailable

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### UiSetWidth

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| width | plain | f32 |

---

### WarnIfDebugBuild

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### WidgetsGlobalThemePreferenceButtons

- **Type:** Procedural
- **Identity:** No
- **Effect:** local

---

### WindowPlace

- **Type:** Procedural
- **Identity:** Reference
- **Effect:** host

#### Constructor Arguments

| Name | Kind | Type |
|------|------|------|
| posX | plain | f32 |
| posY | plain | f32 |
| width | plain | f32 |
| height | plain | f32 |

---

## Fetcher Nodes

### FetchCaptureResult

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| requestId | u64 |
| status | u8 |
| width | u32 |
| height | u32 |
| reason | s |
| data | u8h |
| refusedUploads | u64 |
| unknownTextures | u64 |

---

### FetchCommandEnterPressed

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| pressed | b |
| shiftPressed | b |

---

### FetchF1KeyPressed

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| pressed | b |

---

### FetchF2KeyPressed

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| pressed | b |

---

### FetchF8KeyPressed

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| pressed | b |

---

### FetchFrameMetrics

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| interpretUs | u64 |
| passNr | u64 |

---

### FetchPaintBudget

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| vertices | u64 |
| budget | u64 |
| skipped | u32 |

---

### FetchPixelsPerPoint

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| pixelsPerPoint | f32 |

---

### FetchR10

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| idsTrue | u64h |
| idsFalse | u64h |

---

### FetchR16ScrollDelta

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| x | f32 |
| y | f32 |

---

### FetchR17Modifiers

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| alt | b |
| ctrl | b |
| shift | b |
| macCmd | b |
| command | b |

---

### FetchR19ZoomDelta

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| zoom | f32 |

---

### FetchR20Pointer

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| x | f32 |
| y | f32 |
| valid | b |

---

### FetchR21UiRects

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| seqs | u64h |
| minX | f32h |
| minY | f32h |
| maxX | f32h |
| maxY | f32h |

---

### FetchR22StarvedTextures

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |

---

### FetchR23CanvasWheel

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| scrollXs | f32h |
| scrollYs | f32h |
| zooms | f32h |
| hoverXs | f32h |
| hoverYs | f32h |

---

### FetchR24CanvasPointers

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| originXs | f32h |
| originYs | f32h |
| posXs | f32h |
| posYs | f32h |
| mods | u8h |

---

### FetchR25EtColWidths

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| counts | u64h |
| widths | f32h |

---

### FetchR26KeyCaptures

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| codes | u8h |
| mods | u8h |
| edges | u8h |

---

### FetchR27Windows

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| minX | f32h |
| minY | f32h |
| maxX | f32h |
| maxY | f32h |
| z | u32h |
| collapsed | u8h |
| needW | f32h |
| needH | f32h |
| workMinX | f32 |
| workMinY | f32 |
| workMaxX | f32 |
| workMaxY | f32 |

---

### FetchR28TextRects

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| rects | f32h |
| rows | u32h |
| rowCounts | u32h |

---

### FetchR29Console

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| kinds | u8h |
| lens | u32h |
| data | u8h |

---

### FetchR33InputAreas

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| kinds | u8h |
| lens | u32h |
| data | u8h |

---

### FetchR7

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| responses | u32h |

---

### FetchR9EtPrefetch

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| values | u64h |

---

### FetchR9F64

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| values | f64h |

---

### FetchR9I64

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| values | i64h |

---

### FetchR9S

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| values | sh |

---

### FetchR9U64

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| ids | u64h |
| values | u64h |

---

### FetchShellChords

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| chords | u64 |

---

### FetchVideoCapabilities

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| codecIds | u64h |
| flags | u32h |

---

### FetchVideoStreamInfo

- **Type:** Fetcher

#### Return Values

| Name | Type |
|------|------|
| info | u64h |

---
