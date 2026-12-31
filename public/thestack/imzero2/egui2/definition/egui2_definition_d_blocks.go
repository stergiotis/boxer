package definition

import (
	"strings"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
)

func definitionsBlock() (blocks []*ir.BuilderFactoryNode) {
	blocks = make([]*ir.BuilderFactoryNode, 0, 64)
	blocks = append(blocks,
		idl.NewBuilderFactoryNode("window").
			WithIdentityId(true).
			AddArguments(idl.NewArgumentsBuilder().EvaluatedArg("label", structWidgetText()).Build()).
			AddMethods(idl.NewMethodBuilder().
				BeginMethod("defaultOpen").Arg("val", ctabb.B).EndMethod().
				BeginMethod("enabled").Arg("val", ctabb.B).EndMethod().
				BeginMethod("interactable").Arg("val", ctabb.B).EndMethod().
				BeginMethod("movable").Arg("val", ctabb.B).EndMethod().
				BeginMethod("resizable").Arg("val", ctabb.B).EndMethod().
				BeginMethod("collapsible").Arg("val", ctabb.B).EndMethod().
				BeginMethod("titleBar").Arg("val", ctabb.B).EndMethod().
				BeginMethod("defaultWidth").Arg("width", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.default_width(width);\n")).EndMethod().
				BeginMethod("defaultHeight").Arg("height", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.default_height(height);\n")).EndMethod().
				BeginMethod("defaultSize").Arg("width", ctabb.F32).Arg("height", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.default_size(egui::vec2(width, height));\n")).EndMethod().
				// defaultPos sets the initial-open position in egui logical
				// pixels (viewport-relative top-left origin). egui retains
				// the user's dragged position after first open, so emitting
				// this every frame is safe — only the first frame the window
				// has no persisted position consumes the hint. Use for
				// click-anchored popups (e.g. fsmview), tooltip-style
				// surfaces, or any "open near my caller" affordance.
				BeginMethod("defaultPos").Arg("posX", ctabb.F32).Arg("posY", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.default_pos(egui::pos2(pos_x, pos_y));\n")).EndMethod().
				BeginMethod("minWidth").Arg("width", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.min_width(width);\n")).EndMethod().
				BeginMethod("minHeight").Arg("height", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.min_height(height);\n")).EndMethod().
				// alwaysOnTop lifts the window from the default
				// egui::Order::Middle layer to egui::Order::Foreground so
				// it floats above ordinary windows (and below tooltips,
				// which sit on Order::Tooltip). Use for inspector-style
				// floating surfaces that tether to a caller widget — if
				// the surface they reference can be obscured by a normal
				// window, the visual tether (bezier connector etc.)
				// reads backwards. egui orders within the same Order
				// layer by LayerId / interaction recency, so multiple
				// always-on-top windows still draw above any
				// Order::Middle siblings without colliding with the
				// foreground bezier overlay (which lives on its own
				// LayerId, `imzero-absolute-overlay`).
				BeginMethod("alwaysOnTop").Arg("val", ctabb.B).
				CodeClientRust(rustClientCode("if val { {{Instance}} = {{Instance}}.order(egui::Order::Foreground); }\n")).EndMethod().
				// openBound wires egui::Window's `.open(&mut bool)` close
				// affordance to a Go-side bool via the r10 databinding
				// channel. Pass a non-zero bindingId on every frame the
				// window should render; the matching Go-side call site
				// is StateManager.AddR10Databinding(bindingId, &openFlag).
				// When the user clicks the title-bar X, egui flips the
				// bool to false; the Window apply code records the
				// transition on r10 so the next Sync writes through to
				// the caller's openFlag, which the WindowHost reads to
				// trigger Close+Unmount on the next frame. bindingId==0
				// disables the close affordance (the default; preserves
				// pre-binding behaviour for any in-tree c.Window usage).
				BeginMethod("openBound").Arg("bindingId", ctabb.U64).
				CodeClientRust(rustClientCode("self.scratch_open_binding_id = binding_id;\n")).EndMethod().
				// dragFromTitleBar restricts moving the window to dragging
				// its title bar (egui::WindowDrag::TitleBar). egui then
				// places its `__title_click` widget even on a
				// non-collapsible window, which is what the apply block
				// reads TITLE_DOUBLE_CLICKED from.
				BeginMethod("dragFromTitleBar").Arg("val", ctabb.B).
				CodeClientRust(rustClientCode("if val { {{Instance}} = {{Instance}}.drag_area(egui::WindowDrag::TitleBar); }\n")).EndMethod().
				// maximized pins the window to the rect its parent Ui has
				// left free (the root Ui after the shell's panels), and puts
				// the window back where it was on the first frame it is
				// emitted without the flag. egui has no maximize state of
				// its own; the caller owns the flag (typically toggled on
				// TITLE_DOUBLE_CLICKED) and the restore rect lives in egui
				// temp memory keyed by the window id.
				BeginMethod("maximized").Arg("val", ctabb.B).
				CodeClientRust(rustClientCode("self.scratch_window_maximized = val;\n")).EndMethod().
				// ofShell marks a window the shell draws at the top level,
				// where the rect its parent Ui has left free is the desktop
				// between the shell's panels. That rect is reported as the
				// work area, the window stays inside it, and so does every
				// window drawn after it in the frame: none covers the
				// panels, which hold the control that says what waits on
				// the person (ADR-0324 §SD2). A window drawn inside an app
				// must not set it: what is free there is the app's own area.
				BeginMethod("ofShell").Arg("val", ctabb.B).
				CodeClientRust(rustClientCode("self.scratch_window_of_shell = val;\n")).EndMethod().
				Build()...).
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			// The construction code expands inside `let mut w = <here>` —
			// only one expression fits in that RHS. The OpenBound scratch
			// state lives on ImZeroFffi (scratch_open_binding_id) so the
			// openBound method body can write to self.* and the apply
			// block below drains it with std::mem::take; no outer-scope
			// let is needed and the construction stays a single
			// expression (see ImZeroFffi struct comment).
			WithConstructionCodeClientRust(
				rustClientCode("egui::Window::new(label).id({{Id}});\n")).
			WithApplyCodeClientRust(rustClientCode(`
				let open_binding_id = std::mem::take(&mut self.scratch_open_binding_id);
				// maximized: save the outer rect on the first maximized
				// frame, pin to the free rect while the flag holds, and on
				// the first frame without it re-seed position and size from
				// the saved rect once (pinning for a single frame writes the
				// Area and Resize state back; the next frame is movable and
				// resizable again).
				let maximized = std::mem::take(&mut self.scratch_window_maximized);
				let restore_id = {{Id}}.with("__imzero2_restore_rect");
				// The rect left free by the shell's panels — what maximized
				// fills and, for a window of the shell, the work area
				// reported to Go (fetchR27Windows).
				let free = {{EguiUiOptionalOuter}}
					.as_ref()
					.map(|u| u.available_rect_before_wrap())
					.unwrap_or_else(|| {{EguiContext}}.content_rect());
				if std::mem::take(&mut self.scratch_window_of_shell) {
					self.r27_work_rect = free;
				}
				// Set before the placements below, which lift it for the
				// frame they pin.
				if self.r27_work_rect.is_finite() && self.r27_work_rect.is_positive() {
					{{Instance}} = {{Instance}}.constrain_to(self.r27_work_rect);
				}
				// windowPlace: a one-frame placement from Go wins over the
				// maximized pin and over a pending restore, whose saved rect
				// it supersedes. Pinned the same way as the restore below.
				if let Some(r) = self.pending_window_place.remove(&{{Id}}.value()) {
					{{EguiContext}}.data_mut(|d| d.remove::<egui::Rect>(restore_id));
					{{Instance}} = {{Instance}}.fixed_pos(r.min).fixed_size(r.size()).constrain(false);
				} else if maximized {
					let saved = {{EguiContext}}.data(|d| d.get_temp::<egui::Rect>(restore_id)).is_some();
					if !saved {
						if let Some(r) = {{EguiContext}}.memory(|m| m.area_rect({{Id}})) {
							{{EguiContext}}.data_mut(|d| d.insert_temp(restore_id, r));
						}
					}
					// fixed_rect makes the Area unmovable, and egui then
					// places no title-bar widget; the double-click that
					// restores the window is read off the pointer below.
					// (current_pos would keep it movable, but in title-drag
					// mode egui re-applies the stored pivot after
					// Area::begin and the position is lost.)
					{{Instance}} = {{Instance}}.fixed_rect(free);
				} else if let Some(r) = {{EguiContext}}.data(|d| d.get_temp::<egui::Rect>(restore_id)) {
					{{EguiContext}}.data_mut(|d| d.remove::<egui::Rect>(restore_id));
					// fixed_pos rather than current_pos for the same
					// reason as above: only an unmovable Area keeps the
					// position it is given. Not constrained: the Area still
					// carries the maximized size this frame, and fitting
					// that to the screen would shove the window into the
					// corner. One frame, then movable again.
					{{Instance}} = {{Instance}}.fixed_pos(r.min).fixed_size(r.size()).constrain(false);
				}
				// window_open always defaults to true: Go re-emitting this
				// opcode IS the "I want to be open" signal. egui itself
				// doesn't persist window visibility across frames (only
				// position/size/collapsed are stored in egui::Memory keyed
				// by .id()), so reseeding to true every apply matches the
				// caller's intent. If the user clicks the title-bar X
				// inside the show() body, egui mutates window_open to false
				// via the &mut bool; the post-show transition check pushes
				// that change to r10 so Go's *openFlag flips to false and
				// the next frame skips this opcode entirely. Without the
				// cache reseed, the X-then-toggle reopen path was broken:
				// the stale "false" persisted and w.open(&mut false)
				// silently returned None on every subsequent emit.
				let mut window_open: bool = true;
				let was_open = window_open;
				// Top of the content area; the band above it is the title
				// bar. NaN when the body did not run (collapsed).
				let mut content_top = f32::NAN;
				// How far the content, as laid out this frame, claims more
				// than the body was given. egui grows the window by that much
				// on the next frame, so after a windowPlace it is what the
				// placed size fell short by.
				let mut content_overflow = egui::Vec2::ZERO;
				let retr = if open_binding_id != 0 {
					{{Instance}}.open(&mut window_open).show(c, |ui| {
						content_top = ui.max_rect().top();
						let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						content_overflow = (ui.min_rect().size() - ui.max_rect().size()).max(egui::Vec2::ZERO);
					})
				} else {
					{{Instance}}.show(c, |ui| {
						content_top = ui.max_rect().top();
						let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						content_overflow = (ui.min_rect().size() - ui.max_rect().size()).max(egui::Vec2::ZERO);
					})
				};
				if open_binding_id != 0 && was_open != window_open {
					self.r10_push(open_binding_id, window_open);
				}
				let mut resp2 = ResponseFlags::empty();
                if retr.is_none() {
                    // closed (egui::Window::open(false), or the user
                    // clicked the title-bar X on this frame)
					resp2.insert(ResponseFlags::BLOCK_SKIPPED);
                    self.interpret_outer({{EguiContext}}, &mut None)?;
                } else {
                    let inner = retr.unwrap();
                    resp2.populate(&inner.response);
                    // WINDOW_TOPMOST: this window's Area is the top layer of
                    // egui's Middle order — the shell notion of "the active
                    // window" (egui raises a window's layer on any press
                    // inside it). Computed here rather than in populate()
                    // because it is a fact about the window's LAYER, not its
                    // response. Tooltips and combo popups live in Foreground
                    // and cannot take it; another egui::Window can — including
                    // a collapsed one, whose title bar still holds the layer,
                    // which is why this sits above the collapsed check.
                    let topmost = {{EguiContext}}.memory(|m| {
                        m.areas().top_layer_id(egui::Order::Middle)
                            == Some(inner.response.layer_id)
                    });
                    resp2.set(ResponseFlags::WINDOW_TOPMOST, topmost);
                    // TITLE_DOUBLE_CLICKED: egui's own title-bar widget,
                    // present when the window is collapsible or dragged by
                    // its title bar (dragFromTitleBar) — on a collapsible
                    // window egui has already toggled collapse on it. A
                    // window egui made unmovable (fixed_rect, as while
                    // maximized) has no such widget, so a primary
                    // double-click in the band above the content, on this
                    // window's layer, counts too.
                    let wrect = inner.response.rect;
                    let layer = inner.response.layer_id;
                    let in_band = content_top.is_finite()
                        && {{EguiContext}}.input(|i| {
                            i.pointer.button_double_clicked(egui::PointerButton::Primary)
                                && i.pointer.interact_pos().is_some_and(|p| {
                                    p.y >= wrect.top()
                                        && p.y < content_top
                                        && p.x >= wrect.left()
                                        && p.x <= wrect.right()
                                })
                        })
                        && {{EguiContext}}
                            .input(|i| i.pointer.interact_pos())
                            .and_then(|p| {{EguiContext}}.layer_id_at(p))
                            == Some(layer);
                    let title_dbl = in_band
                        || {{EguiContext}}
                            .read_response({{Id}}.with("__title_click"))
                            .is_some_and(|r| r.double_clicked());
                    resp2.set(ResponseFlags::TITLE_DOUBLE_CLICKED, title_dbl);
                    self.r27_windows.push(WindowGeomRow {
                        id: {{Id}}.value(),
                        rect: wrect,
                        collapsed: inner.inner.is_none(),
                        need: wrect.size() + content_overflow,
                    });
                    if inner.inner.is_none() {
                        // collapsed
                        resp2.insert(ResponseFlags::BLOCK_SKIPPED);
                        self.interpret_outer({{EguiContext}}, &mut None)?;
                    } else {
                        // open
                    }
                }
				self.r7_push({{Id}}.value(), resp2);
`)).Build())
	// modal draws its body in an egui::Modal: an Area of the Foreground
	// order, centred, over a backdrop that dims the viewport and takes every
	// press outside the body, so nothing else can be clicked until the
	// caller stops emitting it. Like window it is shown on the context, not
	// in the parent Ui. The body sizes the modal; set its width inside the
	// body (uiSetMinWidth / uiSetMaxWidth). egui's should_close (Escape, a
	// press on the backdrop) is not reported: the callers are decisions the
	// person makes with the body's own buttons.
	blocks = append(blocks, idl.NewBuilderFactoryNode("modal").
		WithIdentityId(true).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(rustClientCode("egui::Modal::new({{Id}});\n")).
		WithApplyCodeClientRust(rustClientCode(`
				let shown = {{Instance}}.show({{EguiContext}}, |ui| {
					let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
				});
				let mut resp = ResponseFlags::empty();
				resp.populate(&shown.response);
				self.r7_push({{Id}}.value(), resp);
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("collapsingHeader").
		WithIdentityId(true).
		AddArguments(idl.NewArgumentsBuilder().EvaluatedArg("label", structWidgetText()).Build()).
		AddMethods(idl.NewMethodBuilder().
			BeginMethod("defaultOpen").Arg("val", ctabb.B).EndMethod().
			BeginMethod("open").Arg("val", ctabb.B).CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.open(Some(val))")).EndMethod().
			BeginMethod("close").Arg("val", ctabb.B).CodeClientRust(rustClientCode("if val { {{Instance}} = {{Instance}}.open(Some(false)); }")).EndMethod().
			Build()...).
		WithSettingBlockIterator(true).
		WithSettingImmediate(true).
		WithSettingRetained(true).
		WithConstructionCodeClientRust(rustClientCode("egui::CollapsingHeader::new(label).id_salt({{Id}});\n")).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						if {{Instance}}.show({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						}).body_returned.is_none() {
							self.r7_push({{Id}}.value(), ResponseFlags::BLOCK_SKIPPED);
							self.interpret_outer({{EguiContext}}, &mut None)?;
						}
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("frame").
		WithIdentityId(true).
		AddMethods(idl.NewMethodBuilder().
			// Uniform margin/radius (existing)
			BeginMethod("innerMargin").Arg("val", ctabb.F32).EndMethod().
			BeginMethod("outerMargin").Arg("val", ctabb.F32).EndMethod().
			BeginMethod("cornerRadius").Arg("val", ctabb.F32).EndMethod().
			// Per-side margins
			BeginMethod("innerMarginSides").Arg("left", ctabb.F32).Arg("right", ctabb.F32).Arg("top", ctabb.F32).Arg("bottom", ctabb.F32).
			CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.inner_margin(egui::Margin{left: left as i8, right: right as i8, top: top as i8, bottom: bottom as i8});\n")).EndMethod().
			BeginMethod("outerMarginSides").Arg("left", ctabb.F32).Arg("right", ctabb.F32).Arg("top", ctabb.F32).Arg("bottom", ctabb.F32).
			CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.outer_margin(egui::Margin{left: left as i8, right: right as i8, top: top as i8, bottom: bottom as i8});\n")).EndMethod().
			// Per-corner radius
			BeginMethod("cornerRadiusSides").Arg("nw", ctabb.U8).Arg("ne", ctabb.U8).Arg("sw", ctabb.U8).Arg("se", ctabb.U8).
			CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.corner_radius(egui::CornerRadius{nw, ne, sw, se});\n")).EndMethod().
			// Colors
			BeginMethod("fill").EvaluatedArg("col", structColor32()).AsColor().
			CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.fill(col);\n")).EndMethod().
			BeginMethod("stroke").Arg("width", ctabb.F32).EvaluatedArg("col", structColor32()).AsColor().
			CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.stroke(egui::Stroke::new(width, col));\n")).EndMethod().
			// Shadow
			BeginMethod("shadow").Arg("offsetX", ctabb.F32).Arg("offsetY", ctabb.F32).Arg("blur", ctabb.U8).Arg("spread", ctabb.U8).EvaluatedArg("col", structColor32()).AsColor().
			CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.shadow(egui::Shadow{offset: [offset_x as i8, offset_y as i8], blur, spread, color: col});\n")).EndMethod().
			// Opacity
			BeginMethod("multiplyWithOpacity").Arg("val", ctabb.F32).EndMethod().
			// Interaction sensing (Frame only reports hover by default)
			BeginMethod("senseClick").
			CodeClientRust(rustClientCode("sense_click = true;\n")).EndMethod().
			BeginMethod("senseDrag").
			CodeClientRust(rustClientCode("sense_drag = true;\n")).EndMethod().
			// focusable — ADR-0177 SD8. Registers a post-body interact rect
			// under a salted focus id, so egui knows this Frame as something
			// that can hold keyboard focus: clicking it focuses it, Tab reaches
			// it, and HasFocus() reads back true.
			//
			// A separate registration from senseClick's, deliberately. That one
			// is the Frame's own click response and a caller may not want it;
			// focus is a different opt-in, and sharing one id would mean a
			// widget could not have one without the other.
			BeginMethod("focusable").
			CodeClientRust(rustClientCode("focusable = true;\n")).EndMethod().
			// captureKeys — ADR-0177 SD3. One bit per keycodes.Code; the
			// widget states what it eats, so F1 and Ctrl+Enter keep reaching
			// their runtime-level owners while this Frame has focus.
			//
			// Registers the focus rect on its own, so a mask alone is enough —
			// capture is gated on has_focus (SD1) and a mask without a focus
			// registration could never fire. It does NOT imply .focusable(),
			// which is the stronger claim: that rect senses CLICKS, and being
			// registered after the body it sits above everything inside. On a
			// Frame wrapping interactive content — a tree's rows, a toolbar —
			// that overlay swallows every click the content was meant to get.
			// So capture asks only for Sense::FOCUSABLE and leaves click-to-
			// focus to .focusable(); a container whose children are clickable
			// takes focus by calling requestFocus when one of them is hit.
			BeginMethod("captureKeys").Arg("mask", ctabb.U64).
			CodeClientRust(rustClientCode("capture_keys_mask = mask;\n")).EndMethod().
			// captureKeyChords — ADR-0334 §SD7. The shortcut form: a key in
			// the mask is taken only while the event's own modifiers are the
			// chord `mods` names (keychord.rs: command held, shift as stated,
			// alt not), so Ctrl+Z is a shortcut and z stays a letter. Reported
			// on R26 like any capture; Go tells the two apart by Command().
			// Registers the focus rect as captureKeys does.
			BeginMethod("captureKeyChords").Arg("mask", ctabb.U64).Arg("mods", ctabb.U8).
			CodeClientRust(rustClientCode("capture_chord_mask = mask;\ncapture_chord_mods = mods;\n")).EndMethod().
			// captureKeyEdges — ADR-0279 §SD1. The capture also takes the
			// releases of the masked keys, and every event carries an edge
			// byte (down, repeat). Opt-in, because an adopter that acts on
			// each captured event would act twice per keystroke.
			BeginMethod("captureKeyEdges").
			CodeClientRust(rustClientCode("capture_key_edges = true;\n")).EndMethod().
			// hoverCursorPointer changes the OS cursor to a pointing
			// hand whenever the pointer is over this Frame — the
			// universal "this is clickable" cue. Only meaningful when
			// the Frame also calls .senseClick() / .senseDrag(), since
			// the cursor is applied to the synthetic Sense layer that
			// those methods install (Frame without sense.* has no
			// response surface to attach a cursor to). Adds nothing to
			// the at-rest visual — discoverability comes from the
			// cursor flip alone, so the Frame stays as quiet as before
			// for non-hovering eyes.
			BeginMethod("hoverCursorPointer").
			CodeClientRust(rustClientCode("hover_cursor_pointer = true;\n")).EndMethod().
			// edgeBarLeft — a bar of width `width` in `col` along the
			// Frame's left edge, painted after the body over the Frame's
			// own fill and stroke, with the Frame's left corner radii. The
			// quote and aside shape — a left rule, no box — which
			// egui::Frame cannot draw, its stroke being all four sides.
			// Painted inside the outer margin, so the bar sits where the
			// stroke would; the caller keeps the body clear of it with an
			// inner margin at least as wide.
			BeginMethod("edgeBarLeft").Arg("width", ctabb.F32).EvaluatedArg("col", structColor32()).AsColor().
			CodeClientRust(rustClientCode("edge_bar_left = Some((width, col));\n")).EndMethod().
			// fillBarLeft — ADR-0440 (proposed) §SD6. Paints a left-anchored
			// horizontal fill bar of `width` in `col` inside the Frame's outer
			// margin, above the Frame's own fill and BELOW the inner body's
			// widgets so cell glyphs over the bar keep full foreground contrast.
			BeginMethod("fillBarLeft").Arg("width", ctabb.F32).EvaluatedArg("col", structColor32()).AsColor().
			CodeClientRust(rustClientCode("fill_bar_left = Some((width, col));\n")).EndMethod().
			// onLine — a Frame in a centred row keeps the height of its
			// content and stands on the row's line, where egui stretches it to
			// the row's height (style::row::show_on_line). For a badge: a
			// line of text, not a row of controls or content that fills.
			BeginMethod("onLine").
			CodeClientRust(rustClientCode("on_line = true;\n")).EndMethod().
			// Preset constructors (reset to themed defaults)
			BeginMethod("presetGroup").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::group({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			BeginMethod("presetWindow").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::window({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			BeginMethod("presetPopup").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::popup({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			BeginMethod("presetMenu").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::menu({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			BeginMethod("presetCanvas").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::canvas({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			BeginMethod("presetDarkCanvas").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::dark_canvas({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			BeginMethod("presetSideTopPanel").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::side_top_panel({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			BeginMethod("presetCentralPanel").
			CodeClientRust(rustClientCode("{{Instance}} = egui::Frame::central_panel({{EguiContext}}.style_of({{EguiContext}}.theme()).as_ref());\n")).EndMethod().
			Build()...).
		WithSettingBlockIterator(true).
		WithSettingImmediate(true).
		WithSettingRetained(true).
		WithConstructionCodeClientRust(rustClientCode("egui::Frame::new();\nlet mut on_line = false;\nlet mut sense_click = false;\nlet mut sense_drag = false;\nlet mut hover_cursor_pointer = false;\nlet mut focusable = false;\nlet mut capture_keys_mask: u64 = 0;\nlet mut capture_chord_mask: u64 = 0;\nlet mut capture_chord_mods: u8 = 0;\nlet mut capture_key_edges = false;\nlet mut edge_bar_left: Option<(f32, egui::Color32)> = None;\nlet mut fill_bar_left: Option<(f32, egui::Color32)> = None;\n")).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let frame_outer_margin = {{Instance}}.outer_margin;
						let frame_corner_radius = {{Instance}}.corner_radius;
						let mut fill_bar_slot: Option<egui::layers::ShapeIdx> = None;
						let body = |ui: &mut egui::Ui| {
							if fill_bar_left.is_some() {
								fill_bar_slot = Some(ui.painter().add(egui::Shape::Noop));
							}
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						};
						let r2 = if on_line {
							imzero2_egui::style::row::show_on_line(ui, egui::Id::new({{Id}}.value()), {{Instance}}, body)
						} else {
							{{Instance}}.show(ui, body)
						};
						if let (Some((bar_width, bar_col)), Some(slot)) = (fill_bar_left, fill_bar_slot) {
							let r = r2.response.rect - frame_outer_margin;
							let w = bar_width.clamp(0.0, r.width().max(0.0));
							if w > 0.0 {
								let bar = egui::Rect::from_min_max(r.min, egui::pos2(r.min.x + w, r.max.y));
								let cr = egui::CornerRadius { nw: frame_corner_radius.nw, sw: frame_corner_radius.sw, ne: 0, se: 0 };
								ui.painter().set(slot, egui::Shape::rect_filled(bar, cr, bar_col));
							}
						}
						if let Some((bar_width, bar_col)) = edge_bar_left {
							// The response rect carries the outer margin; the bar
							// goes where the stroke would, inside it.
							let r = r2.response.rect - frame_outer_margin;
							let bar = egui::Rect::from_min_max(r.min, egui::pos2(r.min.x + bar_width, r.max.y));
							let cr = egui::CornerRadius { nw: frame_corner_radius.nw, sw: frame_corner_radius.sw, ne: 0, se: 0 };
							ui.painter().rect_filled(bar, cr, bar_col);
						}
						let mut resp2 = ResponseFlags::empty();
						if sense_click || sense_drag {
							let mut sense = egui::Sense::hover();
							if sense_click { sense = sense | egui::Sense::click(); }
							if sense_drag { sense = sense | egui::Sense::drag(); }
							let response = ui.interact(r2.response.rect, egui::Id::new({{Id}}.value()).with("sense"), sense);
							let response = if hover_cursor_pointer {
								response.on_hover_cursor(egui::CursorIcon::PointingHand)
							} else {
								response
							};
							resp2.populate(&response);
						} else {
							resp2.populate(&r2.response);
						}
						// ADR-0177 SD8: the focus registration is its own
						// interact, after the body, so it sits ABOVE the content
						// in hit-test order and a click anywhere in the Frame
						// reaches it. request_focus on click rather than relying
						// on egui to focus clickables, so the behaviour does not
						// depend on what the sense flags happen to say.
						//
						// The id expression MUST match focusIdExpr() in
						// egui2_definition_d_keys.go — requestFocus asks for
						// exactly this id, and a mismatch is silent (SD7).
						if focusable || capture_keys_mask != 0 || capture_chord_mask != 0 {
							// click() only when the caller asked to be
							// focusable: that sense makes this overlay eat
							// clicks meant for the body. A capture-only Frame
							// still needs egui to KNOW the id, so it registers
							// with FOCUSABLE alone and stays out of the way.
							let focus_sense = if focusable {
								egui::Sense::click()
							} else {
								egui::Sense::FOCUSABLE
							};
							let fr = ui.interact(
								r2.response.rect,
								`+focusIdExpr("{{Id}}.value()")+`,
								focus_sense,
							);
							if fr.clicked() {
								fr.request_focus();
							}
							if fr.has_focus() {
								resp2 |= ResponseFlags::HAS_FOCUS;
							}
							if fr.gained_focus() {
								resp2 |= ResponseFlags::GAINED_FOCUS;
							}
							if fr.lost_focus() {
								resp2 |= ResponseFlags::LOST_FOCUS;
							}`+keyCaptureHelperRust("{{Id}}.value()", "fr")+`
						}
						self.r7_push({{Id}}.value(), resp2);
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks,
		idl.NewBuilderFactoryNode("comboBox").
			WithIdentityId(true).
			AddArguments(idl.NewArgumentsBuilder().EvaluatedArg("label", structWidgetText()).Build()).
			AddArguments(idl.NewArgumentsBuilder().
				EvaluatedArg("selectedText", structWidgetText()).
				Build()).
			AddMethods(idl.NewMethodBuilder().
				BeginMethod("width").Arg("width", ctabb.F32).EndMethod().
				BeginMethod("height").Arg("height", ctabb.F32).EndMethod().
				BeginMethod("wrap").EndMethod().
				BeginMethod("truncate").EndMethod().
				// The name the accessibility tree gives the closed box, for
				// one with no caption of its own: without it the box has only
				// its value, and a scene or an agent finds it by that or by
				// its id. Nothing is drawn.
				BeginMethod("accessibleName").Arg("name", ctabb.S).
				CodeClientRust(rustClientCode("accessible_name = Some(name);\n")).EndMethod().
				Build()...).
			WithConstructionCodeClientRust(rustClientCode("egui::ComboBox::new({{Id}},label).selected_text(selected_text);\nlet mut accessible_name: Option<String> = None;\n")).
			WithSettingImmediate(true).
			WithSettingRetained(true).
			WithSettingBlockIterator(true).
			WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						// In a wrapping row it moves to the next line as one.
						if imzero2_egui::style::row::keep_whole({{EguiUiOptionalOuter}}.as_mut().unwrap(), {{Id}}, |ui| {
							let shown = {{Instance}}.show_ui(ui, |ui| {
								let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
								return Some(true);
							});
							if let Some(name) = accessible_name {
								ui.ctx().accesskit_node_builder(shown.response.id, |b| b.set_label(name));
							}
							let width = shown.response.rect.width();
							(shown.inner, width)
						}).is_none() {
							self.r7_push({{Id}}.value(), ResponseFlags::BLOCK_SKIPPED);
							self.interpret_outer({{EguiContext}}, &mut None)?;
						}
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("scrollArea").
		AddMethods(
			idl.NewMethodBuilder().
				BeginMethod("hscroll").Arg("val", ctabb.B).EndMethod().
				BeginMethod("vscroll").Arg("val", ctabb.B).EndMethod().
				BeginMethod("animated").Arg("val", ctabb.B).CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.animated(val && !self.animation_freeze);\n")).EndMethod().
				// autoShrink mirrors egui::ScrollArea::auto_shrink([h, v]).
				// false on an axis lets the ScrollArea fill the parent's
				// available space along that axis instead of shrinking to
				// content — load-bearing for "ScrollArea inside a fixed-
				// size panel" patterns where we want the panel size to
				// stay stable as the inner content collapses/expands.
				BeginMethod("autoShrink").Arg("horiz", ctabb.B).Arg("vert", ctabb.B).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.auto_shrink([horiz, vert]);\n")).
				EndMethod().
				// maxHeight mirrors egui::ScrollArea::max_height — a CEILING on the
				// viewport, which with vertical auto-shrink left on is what "as tall
				// as its content, and no taller than this" means.
				//
				// It is not the same as a uiSetMaxHeight on the ui that holds the
				// area, and the difference is the whole reason it exists: that call
				// shrinks what the area is ALLOCATED, and the content is bounded with
				// it, so the area reports that everything fits — no scrollbar, and the
				// wheel goes to whatever encloses it. Measured in play's params block,
				// where the rows past the ceiling were simply unreachable.
				BeginMethod("maxHeight").Arg("height", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.max_height(height);\n")).
				EndMethod().
				// minScrolledHeight mirrors egui::ScrollArea::min_scrolled_height:
				// the least a vertically scrolling viewport is made tall, 64 by
				// default. egui applies it after maxHeight and after what the
				// parent has left, so in a space shorter than it the area
				// allocates more than it was given and pushes what follows.
				// Zero keeps the area inside a fixed-size cell.
				BeginMethod("minScrolledHeight").Arg("height", ctabb.F32).
				CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.min_scrolled_height(height);\n")).
				EndMethod().
				Build()...).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(rustClientCode("egui::ScrollArea::neither();\n")).
		// A capture fitted to its content (ADR-0417 §SD4) shows what a
		// scroll would reach: the area scrolls neither way there, so egui
		// lets it grow to its content and clips nothing. What is in the
		// area must have been sent whole; a list that sends the rows in
		// view is a table's, which has its own scroller.
		WithApplyCodeClientRust(rustClientCode(`
					if self.capture_fit {
						{{Instance}} = {{Instance}}.scroll([false, false]).scroll_offset(egui::Vec2::ZERO);
					}
					if {{EguiUiOptionalOuter}}.is_some() {
						{{Instance}}.show({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							// What uiKeepPlace corrected this area's content by.
							crate::imzero2::keep_place::settle(ui);
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())

	{
		// A row and what is in it are told the height of a button, so that
		// every control is centred on one line whatever comes first
		// (style::row in imzero2_egui). A column inside a row puts the
		// spacing back: its controls are not on the row's line, and would
		// otherwise stand further apart than in the same column elsewhere.
		// horizontalCentered takes all the height there is, and
		// horizontalTop has no centre line; both are left as egui has them.
		blocks = append(blocks, idl.NewBuilderFactoryNode("horizontal").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(
				rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						imzero2_egui::style::row::with_control_height({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							ui.horizontal(|ui| {
								let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							});
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
		// horizontalLeftToRight is horizontal that always runs left to
		// right. egui's horizontal runs right to left inside a container
		// that prefers it — a right-aligned table cell or bubble — which
		// reverses a row of widgets drawn there (ADR-0363 §M7, proposed).
		blocks = append(blocks, idl.NewBuilderFactoryNode("horizontalLeftToRight").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(
				rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						imzero2_egui::style::row::with_control_height({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							let initial = egui::vec2(ui.available_size_before_wrap().x, ui.spacing().interact_size.y);
							ui.allocate_ui_with_layout(initial, egui::Layout::left_to_right(egui::Align::Center), |ui| {
								let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							});
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
		blocks = append(blocks, idl.NewBuilderFactoryNode("horizontalCentered").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(
				rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().horizontal_centered(|ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
		blocks = append(blocks, idl.NewBuilderFactoryNode("horizontalTop").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(
				rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().horizontal_top(|ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
		blocks = append(blocks, idl.NewBuilderFactoryNode("horizontalWrapped").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(
				rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						imzero2_egui::style::row::with_control_height({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							ui.horizontal_wrapped(|ui| {
								let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							});
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
		blocks = append(blocks, idl.NewBuilderFactoryNode("vertical").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().vertical(|ui| {
							imzero2_egui::style::row::leave_row(ui);
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
		blocks = append(blocks, idl.NewBuilderFactoryNode("verticalCentered").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().vertical_centered(|ui| {
							imzero2_egui::style::row::leave_row(ui);
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
		blocks = append(blocks, idl.NewBuilderFactoryNode("verticalCenteredJustified").
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(ir.EmptyCode).
			WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().vertical_centered_justified(|ui| {
							imzero2_egui::style::row::leave_row(ui);
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	}
	// tintedScope — paints a colored background fill at the current ui's
	// max_rect before running the inner block. Cheaper than Frame when all
	// you want is a row/cell tint (Frame allocates a child ui sized to its
	// content, which doesn't fill the parent's available area without
	// extra coercion). Useful inside table cells where you want to colour
	// the entire cell rect behind the cell content (egui_extras gives each
	// cell ui a max_rect equal to the column rect).
	blocks = append(blocks, idl.NewBuilderFactoryNode("tintedScope").
		WithIdentityId(true).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg("col", ctabb.U32).AsColor().
			Build()).
		AddMethods(idl.NewMethodBuilder().
			// senseClick — adds an `ui.interact(outer_rect, …, Sense::click() | hover())`
			// over the scope after content runs, and pushes the resulting
			// ResponseFlags to r7 keyed by the tinted scope's id. Without
			// this method the scope is purely decorative (paint + body).
			BeginMethod("senseClick").
			CodeClientRust(rustClientCode("sense_click = true;\n")).EndMethod().
			// stroke — paints a rect_stroke around the (margin-shrunk)
			// outer rect after the fill and before the content, producing
			// a coloured outline of the scope. Caller may pass a
			// transparent fill in the constructor to get a border-only
			// look.
			BeginMethod("stroke").Arg("width", ctabb.F32).Arg("strokeCol", ctabb.U32).AsColor().
			CodeClientRust(rustClientCode("stroke_width = width;\nstroke_col_u32 = stroke_col;\nstroke_set = true;\n")).EndMethod().
			// outerMargin — gap (in points) between the cell's max_rect
			// edge and the painted fill / stroke / click rect. Default 0.
			BeginMethod("outerMargin").Arg("width", ctabb.F32).
			CodeClientRust(rustClientCode("outer_margin = width;\n")).EndMethod().
			// innerMargin — additional inset (in points) between the
			// painted outer rect and the rect handed to the inner ui
			// builder. Default 0. With both margins 0 the behaviour
			// matches the unadorned tintedScope (no scope_builder).
			BeginMethod("innerMargin").Arg("width", ctabb.F32).
			CodeClientRust(rustClientCode("inner_margin = width;\n")).EndMethod().
			Build()...).
		WithSettingImmediate(true).
		WithSettingRetained(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(rustClientCode(`0u8;
let mut sense_click: bool = false;
let mut stroke_set: bool = false;
let mut stroke_width: f32 = 0.0;
let mut stroke_col_u32: u32 = 0;
let mut outer_margin: f32 = 0.0;
let mut inner_margin: f32 = 0.0;
`)).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let cell_rect = ui.max_rect();
						let outer_rect = cell_rect.shrink(outer_margin);
						let fill_col = color32_from_rgba_u32(col);
						if fill_col.a() > 0 {
							ui.painter().rect_filled(outer_rect, 0.0, fill_col);
						}
						if stroke_set && stroke_width > 0.0 {
							let stroke = egui::Stroke::new(stroke_width, color32_from_rgba_u32(stroke_col_u32));
							ui.painter().rect_stroke(outer_rect, 0.0, stroke, egui::StrokeKind::Inside);
						}
						if outer_margin == 0.0 && inner_margin == 0.0 {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						} else {
							let inner_rect = outer_rect.shrink(inner_margin);
							ui.scope_builder(
								egui::UiBuilder::new().max_rect(inner_rect),
								|ui| {
									let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
								},
							);
						}
						if sense_click {
							let response = ui.interact(
								outer_rect,
								egui::Id::new({{Id}}.value()).with("tinted_scope_sense"),
								egui::Sense::click() | egui::Sense::hover(),
							);
							let mut resp_flags = ResponseFlags::empty();
							resp_flags.populate(&response);
							self.r7_push({{Id}}.value(), resp_flags);
						}
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("group").
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().group(|ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("scope").
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().scope(|ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("indent").
		WithIdentityId(true).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().indent({{Id}}, |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("pushId").
		WithIdentityId(true).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().push_id({{Id}}, |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("enabledUi").
		AddArguments(idl.NewArgumentsBuilder().PlainArg("enabled", ctabb.B).Build()).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						// Ui::add_enabled_ui, moving to the next line of a
						// wrapping row as one.
						imzero2_egui::style::row::scope({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							if !enabled {
								ui.disable();
							}
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("menuBar").
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(rustClientCode("egui::MenuBar::new();")).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{Instance}}.ui({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("menuButton").
		WithSettingBlockIterator(true).
		AddArguments(idl.NewArgumentsBuilder().EvaluatedArg("atoms", structAtoms()).Build()).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let retr = {{EguiUiOptionalOuter}}.as_mut().unwrap().menu_button(atoms, |ui| {
							super::menu::menu_body(ui, |ui| {
								let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							});
						});
						if retr.inner.is_none() {
							self.interpret_outer({{EguiContext}}, &mut None)?;
						}
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("allocateUiAtRect").
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg("minX", ctabb.F32).PlainArg("minY", ctabb.F32).
			PlainArg("maxX", ctabb.F32).PlainArg("maxY", ctabb.F32).
			Build()).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let parent_ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let origin = parent_ui.min_rect().min;
						parent_ui.scope_builder(
							egui::UiBuilder::new().max_rect(egui::Rect::from_min_max(
								egui::pos2(origin.x + min_x, origin.y + min_y),
								egui::pos2(origin.x + max_x, origin.y + max_y),
							)),
							|ui| {
								let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							},
						);
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	blocks = append(blocks, idl.NewBuilderFactoryNode("uiWithLayout").
		WithSettingBlockIterator(true).
		AddMethods(idl.NewMethodBuilder().
			BeginMethod("mainDirLeftToRight").CodeClientRust(rustClientCode("layout.main_dir = egui::Direction::LeftToRight;")).EndMethod().
			BeginMethod("mainDirRightToLeft").CodeClientRust(rustClientCode("layout.main_dir = egui::Direction::RightToLeft;")).EndMethod().
			BeginMethod("mainDirTopDown").CodeClientRust(rustClientCode("layout.main_dir = egui::Direction::TopDown;")).EndMethod().
			BeginMethod("mainDirBottomUp").CodeClientRust(rustClientCode("layout.main_dir = egui::Direction::BottomUp;")).EndMethod().
			BeginMethod("mainWrap").Arg("wrap", ctabb.B).CodeClientRust(rustClientCode("layout.main_wrap = wrap;")).EndMethod().
			BeginMethod("mainJustify").Arg("justify", ctabb.B).CodeClientRust(rustClientCode("layout.main_justify = justify;")).EndMethod().
			BeginMethod("crossAlignMin").CodeClientRust(rustClientCode("layout.cross_align = egui::Align::Min;")).EndMethod().
			BeginMethod("crossAlignCenter").CodeClientRust(rustClientCode("layout.cross_align = egui::Align::Center;")).EndMethod().
			BeginMethod("crossAlignMax").CodeClientRust(rustClientCode("layout.cross_align = egui::Align::Max;")).EndMethod().
			BeginMethod("crossJustify").Arg("justify", ctabb.B).CodeClientRust(rustClientCode("layout.cross_justify = justify;")).EndMethod().
			Build()...).
		WithConstructionCodeClientRust(rustClientCode(`false;
let mut layout = egui::Layout::default();`)).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						{{EguiUiOptionalOuter}}.as_mut().unwrap().with_layout(layout, |ui| {
							if layout.is_vertical() {
								imzero2_egui::style::row::leave_row(ui);
							}
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	// sizedPanelApplyCode shows a side, top or bottom panel, and keeps the
	// size it stored across a sizing pass. egui runs one when a window's
	// resize drag starts: it lays the content out at the window's minimum
	// width and discards the frame, but a panel stores the size it got there,
	// so a resizable panel inside a window collapsed to its minimum on every
	// window resize. The size stored before the pass is put back after it.
	// The panel's node in the accessibility tree gets its rectangle, which is
	// how a layout check knows where a pane is.
	sizedPanelApplyCode := `
					if {{EguiUiOptionalOuter}}.is_some() {
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let kept = if ui.is_sizing_pass() {
							egui::containers::panel::PanelState::load(ui.ctx(), {{Id}})
						} else {
							None
						};
						let shown = {{Instance}}.show(ui, |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							ui.unique_id()
						});
						super::a11y::mark_area(ui.ctx(), shown.inner, egui::accesskit::Role::Pane, shown.response.rect);
						if let Some(state) = kept {
							ui.ctx().data_mut(|d| d.insert_persisted({{Id}}, state));
						}
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`
	for _, item := range []struct {
		suffix    string
		applyCode string
	}{
		{
			applyCode: `
					if {{EguiUiOptionalOuter}}.is_some() {
						{{Instance}}.show({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							super::a11y::mark_area(ui.ctx(), ui.unique_id(), egui::accesskit::Role::Main, ui.max_rect());
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`,
			suffix: "Inside",
		},
		{
			// egui 0.35 removed `Panel::show(&Context)`; a panel now renders
			// inside a `Ui`. The root variant shows into the top-level `Ui`
			// that `interpret_commands_outer` threads through as
			// `EguiUiOptionalOuter` (its `else` arm still drains the body when
			// no `Ui` is present, keeping the opcode stream balanced).
			applyCode: `
					if {{EguiUiOptionalOuter}}.is_some() {
						{{Instance}}.show({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							super::a11y::mark_area(ui.ctx(), ui.unique_id(), egui::accesskit::Role::Main, ui.max_rect());
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`,
			suffix: "",
		},
	} {
		// A panel inside a window takes the window's ground, not the panel fill
		// (style::panel in imzero2_egui).
		sizedApply, centralApply := sizedPanelApplyCode, item.applyCode
		if item.suffix == "Inside" {
			sizedApply = strings.ReplaceAll(sizedApply, "{{Instance}}.show(ui,", "{{Instance}}.frame(imzero2_egui::style::panel::inside_frame(ui)).show(ui,")
			centralApply = strings.ReplaceAll(centralApply, "{{Instance}}.show(", "{{Instance}}.frame(imzero2_egui::style::panel::inside_central_frame({{EguiUiOptionalOuter}}.as_ref().unwrap())).show(")
		}
		{
			methods := idl.NewMethodBuilder().
				BeginMethod("resizable").Arg("val", ctabb.B).EndMethod().
				BeginMethod("defaultSize").Arg("val", ctabb.F32).EndMethod().
				// maxSize bounds what the panel may take, whatever its default or
				// the person's drag asked for: the way to keep room for the
				// central panel.
				BeginMethod("maxSize").Arg("val", ctabb.F32).EndMethod().
				BeginMethod("exactSize").Arg("val", ctabb.F32).EndMethod().
				Build()
			blocks = append(blocks, idl.NewBuilderFactoryNode(naming.MustBeValidStylableName("panelTop"+item.suffix)).
				AddMethods(methods...).
				WithIdentityId(true).
				WithSettingImmediate(true).
				WithSettingBlockIterator(true).
				WithConstructionCodeClientRust(rustClientCode("egui::Panel::top({{Id}});\n")).
				WithApplyCodeClientRust(rustClientCode(sizedApply)).Build())
			blocks = append(blocks, idl.NewBuilderFactoryNode(naming.MustBeValidStylableName("panelBottom"+item.suffix)).
				AddMethods(methods...).
				WithIdentityId(true).
				WithSettingImmediate(true).
				WithSettingBlockIterator(true).
				WithConstructionCodeClientRust(rustClientCode("egui::Panel::bottom({{Id}});\n")).
				WithApplyCodeClientRust(rustClientCode(sizedApply)).Build())
		}
		{
			methods := idl.NewMethodBuilder().
				BeginMethod("resizable").Arg("val", ctabb.B).EndMethod().
				BeginMethod("defaultSize").Arg("val", ctabb.F32).EndMethod().
				// maxSize bounds what the panel may take, whatever its default or
				// the person's drag asked for: the way to keep room for the
				// central panel.
				BeginMethod("maxSize").Arg("val", ctabb.F32).EndMethod().
				BeginMethod("exactSize").Arg("val", ctabb.F32).EndMethod().
				Build()
			blocks = append(blocks, idl.NewBuilderFactoryNode(naming.MustBeValidStylableName("panelLeft"+item.suffix)).
				AddMethods(methods...).
				WithIdentityId(true).
				WithSettingImmediate(true).
				WithSettingBlockIterator(true).
				WithConstructionCodeClientRust(rustClientCode("egui::Panel::left({{Id}});\n")).
				WithApplyCodeClientRust(rustClientCode(sizedApply)).Build())
			blocks = append(blocks, idl.NewBuilderFactoryNode(naming.MustBeValidStylableName("panelRight"+item.suffix)).
				AddMethods(methods...).
				WithIdentityId(true).
				WithSettingImmediate(true).
				WithSettingBlockIterator(true).
				WithConstructionCodeClientRust(rustClientCode("egui::Panel::right({{Id}});\n")).
				WithApplyCodeClientRust(rustClientCode(sizedApply)).Build())
		}
		// egui::CentralPanel has no id and no size methods — it fills the
		// remaining area. egui 0.35 unified panel showing: CentralPanel::show
		// now takes a `&mut Ui` like the side/top panels, so both the root and
		// inside variants use the shared item.applyCode (show into
		// EguiUiOptionalOuter when present; the root Ui comes from
		// interpret_commands_outer).
		{
			blocks = append(blocks, idl.NewBuilderFactoryNode(naming.MustBeValidStylableName("panelCentral"+item.suffix)).
				WithSettingImmediate(true).
				WithSettingBlockIterator(true).
				WithConstructionCodeClientRust(rustClientCode("egui::CentralPanel::default();\n")).
				WithApplyCodeClientRust(rustClientCode(centralApply)).Build())
		}
	}
	{
		// Note: this applyCode is shared between Grid below and any other
		// `Instance.show(ui, |ui| ...)`-shaped block iterators. The else-arm
		// drains body opcodes when u=None so the Rust drain reads a balanced
		// stream and doesn't terminate early on an inner `End` (ADR-0012).
		applyCode := rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						imzero2_egui::style::row::with_own_height({{EguiUiOptionalOuter}}.as_mut().unwrap(), |ui| {
							{{Instance}}.show(ui, |ui| {
								let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							});
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)
		methods := idl.NewMethodBuilder().
			BeginMethod("numColumns").Arg("val", ctabb.U32).CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.num_columns(val as usize);\n")).EndMethod().
			BeginMethod("striped").Arg("val", ctabb.B).EndMethod().
			BeginMethod("minColWidth").Arg("val", ctabb.F32).EndMethod().
			BeginMethod("minRowHeight").Arg("val", ctabb.F32).EndMethod().
			BeginMethod("maxColWidth").Arg("val", ctabb.F32).EndMethod().
			BeginMethod("startRow").Arg("val", ctabb.U64).CodeClientRust(rustClientCode("{{Instance}} = {{Instance}}.start_row(val as usize);\n")).EndMethod().
			Build()
		blocks = append(blocks, idl.NewBuilderFactoryNode("grid").
			AddMethods(methods...).
			WithIdentityId(true).
			WithSettingImmediate(true).
			WithSettingBlockIterator(true).
			WithConstructionCodeClientRust(rustClientCode("egui::Grid::new({{Id}});\n")).
			WithApplyCodeClientRust(applyCode).Build())
	}
	// hoverText wraps its body in a `ui.scope(...)` and attaches a plain-text
	// tooltip to an overlay interact-widget placed over the scope's rect.
	//
	// Why the extra `ui.interact(...)` after the scope: egui's `ui.scope`
	// registers its own response widget at child-ui construction (before the
	// body runs), so in the back-to-front hit-test order the scope sits
	// *behind* its children. The interaction snapshot only marks a
	// non-interactive widget as hovered when it lies *above* the topmost
	// interactive widget, so the scope's response reports hovered=false
	// while the pointer is over an inner button and `on_hover_text` returns
	// without scheduling a tooltip. Re-interacting after the body runs adds
	// a widget to the top of the stack whose response reports hover
	// correctly. Same technique as the Frame block uses for senseClick.
	blocks = append(blocks, idl.NewBuilderFactoryNode("hoverText").
		AddArguments(idl.NewArgumentsBuilder().PlainArg("text", ctabb.S).Build()).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let scope_resp = imzero2_egui::style::row::scope(ui, |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						}).response;
						let hover_resp = ui.interact(
							scope_resp.rect,
							scope_resp.id.with("imzero2_hover_text"),
							egui::Sense::hover(),
						);
						let _ = hover_resp.on_hover_text(text);
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	// accessibleRegion names the rect its body draws in, as one node of the
	// accessibility tree: role "unknown" (egui's WidgetType::Other), the name
	// given, and the bounds of the part of the body that is visible — its rect
	// clipped to the enclosing ui's clip, so inside a scroll area it is the
	// viewport's share, not the whole content. It exists so a headless driver
	// can find where a painter-drawn artifact sits — to crop a capture to it or
	// scope a measurement to it (ADR-0266, proposed, §SD1). Nothing is drawn
	// and no interaction is added. The body's own nodes stay parented where
	// they were: the region node is created after them, so it names an area,
	// not a subtree.
	blocks = append(blocks, idl.NewBuilderFactoryNode("accessibleRegion").
		AddArguments(idl.NewArgumentsBuilder().PlainArg("name", ctabb.S).Build()).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let scope_resp = imzero2_egui::style::row::scope(ui, |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
						}).response;
						scope_resp.widget_info(|| {
							egui::WidgetInfo::labeled(egui::WidgetType::Other, true, name.as_str())
						});
						let visible = scope_resp.rect.intersect(ui.clip_rect());
						ui.ctx().accesskit_node_builder(scope_resp.id, |b| {
							b.set_bounds(egui::accesskit::Rect {
								x0: visible.min.x.into(),
								y0: visible.min.y.into(),
								x1: visible.max.x.into(),
								y1: visible.max.y.into(),
							});
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	// accessibleList makes its body one labelled list in the accessibility
	// tree (role ListBox, `len` rows) for the accessibleListItem rows drawn
	// inside it. The row marked current becomes the list's active
	// descendant, which is how a screen reader follows a cursor that moves
	// through the rows while egui's focus stays on the list's own widget
	// (ADR-0363 §M2, proposed). `len` counts every row, drawn or not, so a
	// list that draws only the rows near the view still says how long it is.
	blocks = append(blocks, idl.NewBuilderFactoryNode("accessibleList").
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg("name", ctabb.S).
			PlainArg("len", ctabb.U32).
			Build()).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						ui.scope(|ui| {
							let frame = crate::imzero2::a11y::begin_list(ui, name.as_str(), len);
							self.a11y_lists.push(frame);
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							if let Some(frame) = self.a11y_lists.pop() {
								crate::imzero2::a11y::end_list(ui.ctx(), frame, ui.min_rect());
							}
						});
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	// accessibleListItem draws its body as one row of the enclosing
	// accessibleList: role ListBoxOption at `index` (0-based) of the list's
	// `len`. `key` names the row for as long as it exists — a message id,
	// a record id — so its node keeps its id when rows before it come and
	// go. `selected` is 0 where selection does not apply, 1 not selected,
	// 2 selected. One row per list should be `current`. Outside a list it
	// is a row of nothing and only keeps its stable id.
	blocks = append(blocks, idl.NewBuilderFactoryNode("accessibleListItem").
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg("key", ctabb.U64).
			PlainArg("index", ctabb.U32).
			PlainArg("selected", ctabb.U8).
			PlainArg("current", ctabb.B).
			Build()).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let builder = crate::imzero2::a11y::row_builder(ui, key, self.a11y_lists.last());
						let r = ui.scope_builder(builder, |ui| {
							let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
							ui.unique_id()
						});
						crate::imzero2::a11y::mark_row(
							ui.ctx(),
							self.a11y_lists.last_mut(),
							r.inner,
							r.response.rect,
							index,
							selected,
							current,
						);
					} else {
						self.interpret_outer({{EguiContext}}, &mut None)?;
					}
`)).Build())
	// hoverUi captures BOTH a tooltip body and a target body as deferred
	// blocks. At render time the target body runs inside a `ui.scope(...)` and
	// an overlay interact-widget on top of the scope's rect is decorated with
	// `on_hover_ui(|ui| replay_tip)`. Each block map has a single entry keyed
	// by 0; the framework has no zero-key variant, so we reuse the u32-keyed
	// map with a dummy key. See hoverText for why the explicit ui.interact is
	// needed.
	blocks = append(blocks, idl.NewBuilderFactoryNode("hoverUi").
		WithDeferredBlockMap("tip", ctabb.U32).
		WithDeferredBlockMap("target", ctabb.U32).
		WithSettingImmediate(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let mut tip_blocks = self.io.read_deferred_block_map_u32()?;
						let mut target_blocks = self.io.read_deferred_block_map_u32()?;
						let tip = tip_blocks.drain().next().map(|(_, v)| v);
						let target = target_blocks.drain().next().map(|(_, v)| v);
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let scope_resp = imzero2_egui::style::row::scope(ui, |ui| {
							if let Some(block) = &target {
								let _ = self.replay_deferred_block_logged({{EguiContext}}, ui, block);
							}
						}).response;
						let hover_resp = ui.interact(
							scope_resp.rect,
							scope_resp.id.with("imzero2_hover_ui"),
							egui::Sense::hover(),
						);
						if let Some(block) = tip {
							let ctx_cloned = hover_resp.ctx.clone();
							let _ = hover_resp.on_hover_ui(|ui| {
								// As wide as it may be, not as it was in the last
								// frame: egui's on_hover_text does the same.
								ui.set_max_width(ui.spacing().tooltip_width);
								let _ = self.replay_deferred_block_logged(&ctx_cloned, ui, &block);
							});
						}
					} else {
						self.io.skip_deferred_block_map_u32()?;
						self.io.skip_deferred_block_map_u32()?;
					}
`)).
		WithReturnType(structHoverUiDummy()).
		Build())
	// contextMenu wraps a target body and shows a popup body on secondary
	// click, the hoverUi shape with a menu in place of the tooltip.
	//
	// It deliberately does NOT use `Response::context_menu`. That helper
	// reads `secondary_clicked()` off the response it is given, which means
	// the response must sense clicks — and a click-sensing widget covering
	// the whole target rect wins the pointer over every interactive widget
	// drawn inside it, so a menu on a sortable header would eat the sort
	// click. The overlay here senses hover only, exactly as hoverUi's does,
	// and the secondary click is read from the pointer instead. Nothing
	// inside the target loses a click.
	//
	// The hover-only overlay still has to be registered AFTER the body
	// (see hoverText for why): egui marks a non-interactive widget hovered
	// only when it sits above the topmost interactive one, so an overlay
	// created before the body would report hovered=false whenever the
	// pointer is over an inner button — which is where a right-click most
	// often lands.
	//
	// Open/close mirrors `Popup::context_menu`: secondary click opens,
	// primary click on the target closes. Clicks inside the popup are left
	// to egui's own close behaviour.
	blocks = append(blocks, idl.NewBuilderFactoryNode("contextMenu").
		WithDeferredBlockMap("menu", ctabb.U32).
		WithDeferredBlockMap("target", ctabb.U32).
		WithSettingImmediate(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
					if {{EguiUiOptionalOuter}}.is_some() {
						let mut menu_blocks = self.io.read_deferred_block_map_u32()?;
						let mut target_blocks = self.io.read_deferred_block_map_u32()?;
						let menu = menu_blocks.drain().next().map(|(_, v)| v);
						let target = target_blocks.drain().next().map(|(_, v)| v);
						let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
						let scope_resp = ui.scope(|ui| {
							if let Some(block) = &target {
								let _ = self.replay_deferred_block_logged({{EguiContext}}, ui, block);
							}
						}).response;
						let anchor = ui.interact(
							scope_resp.rect,
							scope_resp.id.with("imzero2_context_menu"),
							egui::Sense::hover(),
						);
						if let Some(block) = menu {
							let (secondary, primary) = anchor.ctx.input(|i| {
								(i.pointer.secondary_clicked(), i.pointer.primary_clicked())
							});
							let hovered = anchor.hovered();
							let cmd = if hovered && secondary {
								Some(egui::SetOpenCommand::Bool(true))
							} else if hovered && primary {
								Some(egui::SetOpenCommand::Bool(false))
							} else {
								None
							};
							let ctx_cloned = anchor.ctx.clone();
							let _ = egui::Popup::menu(&anchor)
								.open_memory(cmd)
								.at_pointer_fixed()
								.show(|ui| {
									super::menu::menu_body(ui, |ui| {
										let _ = self.replay_deferred_block_logged(&ctx_cloned, ui, &block);
									});
								});
						}
					} else {
						self.io.skip_deferred_block_map_u32()?;
						self.io.skip_deferred_block_map_u32()?;
					}
`)).
		WithReturnType(structContextMenuDummy()).
		Build())
	blocks = append(blocks, definitionsTableBlock()...)

	for _, w := range blocks {
		if w.ReturnType == nil {
			w.ReturnType = traitBlock()
		}
	}
	return
}
