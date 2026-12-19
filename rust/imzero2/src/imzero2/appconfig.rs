use crate::cli::flags;

#[derive(Debug, Clone)]
pub struct FontTweakConfig {
    pub scale: f32,
    pub y_offset_factor: f32,
    pub y_offset: f32,
}
impl Default for FontTweakConfig {
    fn default() -> Self {
        Self {
            scale: 1.0,
            y_offset_factor: 0.0,
            y_offset: 0.0,
        }
    }
}

#[derive(Debug)]
pub struct AppConfig {
    /// window size
    pub initial_main_window_width: f32,
    /// window size
    pub initial_main_window_height: f32,
    /// window size
    pub inner_min_size_width: f32,
    /// window size
    pub inner_min_size_height: f32,

    /// window title
    pub window_title: String,
    /// app name
    pub app_title: String,

    /// fullscreen
    pub fullscreen: bool,

    /// Monitor to open borderless fullscreen on (`-monitor`), an index into
    /// the windowing system's monitor list. `None` leaves the choice to the
    /// window manager. Implies fullscreen: egui can only place a window on a
    /// chosen monitor by making it fullscreen there, which is also the one
    /// placement Wayland honours from a client.
    pub monitor: Option<usize>,

    /// vsync
    pub vsync: bool,

    /// Colour the root viewport is cleared to each frame
    /// (`-backgroundColorRGBA`, hex `RRGGBB` or `RRGGBBAA`). `None` follows
    /// the active theme's `panel_fill`, which is what keeps the uncovered
    /// root indistinguishable from the panels painted over it.
    ///
    /// Leaving this to eframe's own default is what made the window
    /// semi-transparent under a compositing X11 WM: `eframe::App::clear_color`
    /// defaults to `rgba(12, 12, 12, 180)` — deliberately translucent, so
    /// that switching on `ViewportBuilder::with_transparent` shows an
    /// immediate effect — and whether that alpha then reaches the compositor
    /// is platform business, not something the app decided. The observable is
    /// the window's visual depth: `xwininfo` reports 24 (no alpha channel, so
    /// the alpha is dropped) on the Xwayland/wgpu path measured here, and 32
    /// once transparency is actually requested.
    ///
    /// Desktop (eframe) host only. The headless hosts keep their own opaque
    /// black clear, which is what makes the wgpu and CPU rasterizers
    /// byte-comparable on any pixel the UI does not cover (see
    /// `softraster::CLEAR`).
    pub background_color_rgba: Option<egui::Color32>,

    /// fffi interpreter
    pub fffi_interpreter: bool,

    /// The IDL fingerprint the Go side passed (`-idlFingerprint`, hex);
    /// empty when none was. [`check_idl_fingerprint`] decides on it before
    /// the first frame (ADR-0278 SD6).
    pub idl_fingerprint: String,

    /// path to main font TTF/OTF file (`FontFamily::Proportional` base)
    pub main_font_ttf: String,
    /// path to monospace font TTF/OTF file (`FontFamily::Monospace` base).
    /// Empty leaves Monospace at egui's built-in default (Hack).
    pub mono_font_ttf: String,
    /// path to Phosphor TTF file (ADR-0044 — icon font; fallback in
    /// both families)
    pub phosphor_font_ttf: String,
    /// path to fallback font TTF file (CJK/international coverage;
    /// fallback in both families)
    pub fallback_font_ttf: String,
    /// path to the bold proportional face (`FontFamily::Name("bold")`,
    /// `imzero2_egui::style::tokens::typography::FAMILY_BOLD`). Empty
    /// leaves the bold family an alias of the proportional chain, so
    /// bold text shows at regular weight. Takes the main font's tweak.
    pub bold_font_ttf: String,
    /// main font size in pixels
    pub main_font_size: f32,

    /// per-font tweaks (scale, `y_offset_factor`, `y_offset`)
    pub main_font_tweak: FontTweakConfig,
    pub mono_font_tweak: FontTweakConfig,
    pub phosphor_font_tweak: FontTweakConfig,
    pub fallback_font_tweak: FontTweakConfig,
}
impl Default for AppConfig {
    fn default() -> Self {
        Self {
            initial_main_window_width: 1024.0f32,
            initial_main_window_height: 796.0f32,
            inner_min_size_width: 400.0f32,
            inner_min_size_height: 300.0f32,
            window_title: "imzero2".to_owned(),
            app_title: "imzero2".to_owned(),
            fullscreen: false,
            monitor: None,
            vsync: true,
            background_color_rgba: None,
            fffi_interpreter: true,
            idl_fingerprint: String::new(),
            main_font_ttf: String::new(),
            mono_font_ttf: String::new(),
            phosphor_font_ttf: String::new(),
            fallback_font_ttf: String::new(),
            bold_font_ttf: String::new(),
            main_font_size: 14.0,
            main_font_tweak: FontTweakConfig::default(),
            mono_font_tweak: FontTweakConfig::default(),
            phosphor_font_tweak: FontTweakConfig::default(),
            fallback_font_tweak: FontTweakConfig::default(),
        }
    }
}

impl AppConfig {
    pub fn parse(&mut self, used: &mut roaring::RoaringBitmap, args: &[String]) {
        self.initial_main_window_width = flags::find_flag_value_default_parsable(
            args,
            used,
            "-initialMainWindowWidth",
            self.initial_main_window_width,
        );
        self.initial_main_window_height = flags::find_flag_value_default_parsable(
            args,
            used,
            "-initialMainWindowHeight",
            self.initial_main_window_height,
        );
        self.fullscreen =
            flags::find_flag_value_default_bool(args, used, "-fullscreen", self.fullscreen);
        self.monitor = parse_monitor(&flags::find_flag_default(
            args,
            used,
            "-monitor",
            String::new(),
        ))
        .or(self.monitor);
        self.vsync = flags::find_flag_value_default_bool(args, used, "-vsync", self.vsync);

        self.window_title =
            flags::find_flag_default(args, used, "-windowTitle", self.window_title.clone());
        self.app_title = flags::find_flag_default(args, used, "-appTitle", self.app_title.clone());

        self.background_color_rgba = parse_background_color(&flags::find_flag_default(
            args,
            used,
            "-backgroundColorRGBA",
            String::new(),
        ))
        .or(self.background_color_rgba);
        self.fffi_interpreter = flags::find_flag_value_default_bool(
            args,
            used,
            "-fffiInterpreter",
            self.fffi_interpreter,
        );
        self.idl_fingerprint =
            flags::find_flag_default(args, used, "-idlFingerprint", self.idl_fingerprint.clone());

        self.main_font_ttf =
            flags::find_flag_default(args, used, "-mainFontTTF", self.main_font_ttf.clone());
        self.mono_font_ttf =
            flags::find_flag_default(args, used, "-monoFontTTF", self.mono_font_ttf.clone());
        self.phosphor_font_ttf = flags::find_flag_default(
            args,
            used,
            "-phosphorFontTTF",
            self.phosphor_font_ttf.clone(),
        );
        self.fallback_font_ttf = flags::find_flag_default(
            args,
            used,
            "-fallbackFontTTF",
            self.fallback_font_ttf.clone(),
        );
        self.bold_font_ttf =
            flags::find_flag_default(args, used, "-boldFontTTF", self.bold_font_ttf.clone());
        self.main_font_size = flags::find_flag_value_default_parsable(
            args,
            used,
            "-mainFontSizeInPixels",
            self.main_font_size,
        );

        self.main_font_tweak.scale = flags::find_flag_value_default_parsable(
            args,
            used,
            "-mainFontScale",
            self.main_font_tweak.scale,
        );
        self.main_font_tweak.y_offset_factor = flags::find_flag_value_default_parsable(
            args,
            used,
            "-mainFontYOffsetFactor",
            self.main_font_tweak.y_offset_factor,
        );
        self.main_font_tweak.y_offset = flags::find_flag_value_default_parsable(
            args,
            used,
            "-mainFontYOffset",
            self.main_font_tweak.y_offset,
        );

        self.mono_font_tweak.scale = flags::find_flag_value_default_parsable(
            args,
            used,
            "-monoFontScale",
            self.mono_font_tweak.scale,
        );
        self.mono_font_tweak.y_offset_factor = flags::find_flag_value_default_parsable(
            args,
            used,
            "-monoFontYOffsetFactor",
            self.mono_font_tweak.y_offset_factor,
        );
        self.mono_font_tweak.y_offset = flags::find_flag_value_default_parsable(
            args,
            used,
            "-monoFontYOffset",
            self.mono_font_tweak.y_offset,
        );

        self.phosphor_font_tweak.scale = flags::find_flag_value_default_parsable(
            args,
            used,
            "-phosphorFontScale",
            self.phosphor_font_tweak.scale,
        );
        self.phosphor_font_tweak.y_offset_factor = flags::find_flag_value_default_parsable(
            args,
            used,
            "-phosphorFontYOffsetFactor",
            self.phosphor_font_tweak.y_offset_factor,
        );
        self.phosphor_font_tweak.y_offset = flags::find_flag_value_default_parsable(
            args,
            used,
            "-phosphorFontYOffset",
            self.phosphor_font_tweak.y_offset,
        );

        self.fallback_font_tweak.scale = flags::find_flag_value_default_parsable(
            args,
            used,
            "-fallbackFontScale",
            self.fallback_font_tweak.scale,
        );
        self.fallback_font_tweak.y_offset_factor = flags::find_flag_value_default_parsable(
            args,
            used,
            "-fallbackFontYOffsetFactor",
            self.fallback_font_tweak.y_offset_factor,
        );
        self.fallback_font_tweak.y_offset = flags::find_flag_value_default_parsable(
            args,
            used,
            "-fallbackFontYOffset",
            self.fallback_font_tweak.y_offset,
        );
    }
    pub fn usage(&mut self, w: &mut impl std::io::Write) -> std::io::Result<()> {
        writeln!(w, "usage:")?;
        writeln!(w, "info flags:")?;
        writeln!(w, "\t-help")?;

        writeln!(w, "general flags:")?;
        writeln!(w, "\t-windowTitle [string:{}]", self.window_title)?;
        writeln!(w, "\t-appTitle [string:{}]", self.app_title)?;
        writeln!(
            w,
            "\t-fullscreen [bool:{}]",
            if self.fullscreen { "on" } else { "off" }
        )?;
        writeln!(
            w,
            "\t-monitor [usize:{}]",
            match self.monitor {
                Some(m) => m.to_string(),
                None => "unset".to_owned(),
            }
        )?;
        writeln!(
            w,
            "\t-initialMainWindowWidth [f32:{}]",
            self.initial_main_window_width
        )?;
        writeln!(
            w,
            "\t-initialMainWindowHeight [f32:{}]",
            self.initial_main_window_height
        )?;

        writeln!(w, "graphics flags:")?;
        writeln!(
            w,
            "\t-vsync [bool:{}]",
            if self.vsync { "on" } else { "off" }
        )?;
        writeln!(
            w,
            "\t-backgroundColorRGBA [hex RRGGBB|RRGGBBAA:{}]",
            match self.background_color_rgba {
                Some(c) => {
                    let [r, g, b, a] = c.to_srgba_unmultiplied();
                    format!("{r:02x}{g:02x}{b:02x}{a:02x}")
                }
                None => "theme panel fill".to_owned(),
            }
        )?;

        writeln!(w, "fffi flags:")?;
        writeln!(
            w,
            "\t-fffiInterpreter [bool:{}]",
            if self.fffi_interpreter { "on" } else { "off" }
        )?;
        writeln!(
            w,
            "\t-idlFingerprint [hex u64, required; the Go launcher passes it:{}]",
            self.idl_fingerprint
        )?;

        writeln!(w, "font flags:")?;
        writeln!(w, "\t-mainFontTTF [string:{}]", self.main_font_ttf)?;
        writeln!(w, "\t-monoFontTTF [string:{}]", self.mono_font_ttf)?;
        writeln!(w, "\t-phosphorFontTTF [string:{}]", self.phosphor_font_ttf)?;
        writeln!(w, "\t-fallbackFontTTF [string:{}]", self.fallback_font_ttf)?;
        writeln!(w, "\t-boldFontTTF [string:{}]", self.bold_font_ttf)?;
        writeln!(w, "\t-mainFontSizeInPixels [f32:{}]", self.main_font_size)?;

        writeln!(w, "font tweak flags:")?;
        writeln!(w, "\t-mainFontScale [f32:{}]", self.main_font_tweak.scale)?;
        writeln!(
            w,
            "\t-mainFontYOffsetFactor [f32:{}]",
            self.main_font_tweak.y_offset_factor
        )?;
        writeln!(
            w,
            "\t-mainFontYOffset [f32:{}]",
            self.main_font_tweak.y_offset
        )?;
        writeln!(w, "\t-monoFontScale [f32:{}]", self.mono_font_tweak.scale)?;
        writeln!(
            w,
            "\t-monoFontYOffsetFactor [f32:{}]",
            self.mono_font_tweak.y_offset_factor
        )?;
        writeln!(
            w,
            "\t-monoFontYOffset [f32:{}]",
            self.mono_font_tweak.y_offset
        )?;
        writeln!(
            w,
            "\t-phosphorFontScale [f32:{}]",
            self.phosphor_font_tweak.scale
        )?;
        writeln!(
            w,
            "\t-phosphorFontYOffsetFactor [f32:{}]",
            self.phosphor_font_tweak.y_offset_factor
        )?;
        writeln!(
            w,
            "\t-phosphorFontYOffset [f32:{}]",
            self.phosphor_font_tweak.y_offset
        )?;
        writeln!(
            w,
            "\t-fallbackFontScale [f32:{}]",
            self.fallback_font_tweak.scale
        )?;
        writeln!(
            w,
            "\t-fallbackFontYOffsetFactor [f32:{}]",
            self.fallback_font_tweak.y_offset_factor
        )?;
        writeln!(
            w,
            "\t-fallbackFontYOffset [f32:{}]",
            self.fallback_font_tweak.y_offset
        )?;
        Ok(())
    }
}

/// Decide whether this host may talk to the Go side that launched it, from
/// the IDL fingerprint that side passed (`given`, hex, `0x` optional) and the
/// host's own (`own`, `enums_out::IDL_FINGERPRINT`). Opcode numbers are
/// positions in a sorted list, so a pair generated from different IDLs
/// decodes each other's frames as the wrong calls without failing; the check
/// runs before the first frame and refuses (ADR-0278 SD6). An absent value
/// refuses too: every Go launcher passes one, so its absence is a Go side
/// older than this host or a hand-made launch.
pub fn check_idl_fingerprint(given: &str, own: u64) -> Result<(), String> {
    let given = given.trim();
    if given.is_empty() {
        return Err(format!(
            "no -idlFingerprint given; this host was built from IDL {own:016x}. The Go side and \
             the host must be built from one tree: a Go launcher that passes no fingerprint is \
             older than this host. A host launched by hand needs -idlFingerprint with the value \
             of the Go side it pairs with"
        ));
    }
    let digits = given.strip_prefix("0x").or_else(|| given.strip_prefix("0X")).unwrap_or(given);
    let theirs = u64::from_str_radix(digits, 16)
        .map_err(|e| format!("-idlFingerprint {given:?} is not a hexadecimal u64: {e}"))?;
    if theirs != own {
        return Err(format!(
            "IDL mismatch: the Go side was generated from IDL {theirs:016x}, this host from \
             {own:016x}. The Go side and the host must be built from one tree"
        ));
    }
    Ok(())
}

/// Parses `RRGGBB` / `RRGGBBAA` hex (a leading `#` is tolerated) into a
/// colour. Alpha is read as *straight*, not premultiplied, so `8f8f8fff` is
/// an opaque grey and `8f8f8f80` is the same grey at half coverage.
///
/// An unparsable value warns and yields `None` instead of aborting, unlike
/// the geometry and font flags, where `flags::` panics. The difference is
/// that a fallback exists here and is well defined — the theme's
/// `panel_fill` — so a typo'd colour is not worth refusing to start over.
fn parse_background_color(s: &str) -> Option<egui::Color32> {
    let h = s.strip_prefix('#').unwrap_or(s);
    if h.is_empty() {
        return None;
    }
    // The byte slicing below is not char-boundary safe, so establish that
    // every byte is a hex digit before indexing into it.
    if !matches!(h.len(), 6 | 8) || !h.bytes().all(|b| b.is_ascii_hexdigit()) {
        tracing::warn!(
            value = s,
            "ignoring malformed -backgroundColorRGBA, expected RRGGBB or RRGGBBAA hex"
        );
        return None;
    }
    let byte = |i: usize| {
        u8::from_str_radix(&h[i..i + 2], 16).expect("two validated hex digits parse as u8")
    };
    let (r, g, b) = (byte(0), byte(2), byte(4));
    Some(if h.len() == 8 {
        egui::Color32::from_rgba_unmultiplied(r, g, b, byte(6))
    } else {
        egui::Color32::from_rgb(r, g, b)
    })
}

/// Parses `-monitor`. Empty is "not given"; a malformed index is logged and
/// treated the same, so a typo opens a window rather than failing the launch.
fn parse_monitor(s: &str) -> Option<usize> {
    if s.is_empty() {
        return None;
    }
    let parsed = s.parse::<usize>().ok();
    if parsed.is_none() {
        tracing::warn!(value = s, "ignoring -monitor: not a monitor index");
    }
    parsed
}

#[cfg(test)]
mod idl_fingerprint_tests {
    use super::check_idl_fingerprint as check;

    const OWN: u64 = 0xd136_8138_b9ba_6f98;

    #[test]
    fn the_same_fingerprint_passes() {
        for given in [
            "d1368138b9ba6f98",
            "0xd1368138b9ba6f98",
            "D1368138B9BA6F98",
            " d1368138b9ba6f98 ",
        ] {
            assert_eq!(check(given, OWN), Ok(()), "input {given:?}");
        }
    }

    /// A Go side from another tree is refused, and the message names both
    /// values and what to do about them.
    #[test]
    fn a_different_fingerprint_is_refused() {
        let err = check("0000000000000001", OWN).unwrap_err();
        assert!(err.contains("0000000000000001"), "{err}");
        assert!(err.contains("d1368138b9ba6f98"), "{err}");
        assert!(err.contains("must be built from one tree"), "{err}");
    }

    #[test]
    fn an_absent_or_malformed_fingerprint_is_refused() {
        let err = check("", OWN).unwrap_err();
        assert!(err.contains("d1368138b9ba6f98"), "{err}");
        assert!(err.contains("must be built from one tree"), "{err}");
        for given in ["nothex", "0x", "1d1368138b9ba6f98"] {
            assert!(check(given, OWN).is_err(), "input {given:?}");
        }
    }
}

#[cfg(test)]
mod monitor_tests {
    use super::parse_monitor as parse;

    #[test]
    fn an_index_selects_a_monitor() {
        assert_eq!(parse("0"), Some(0));
        assert_eq!(parse("2"), Some(2));
    }

    #[test]
    fn absent_and_malformed_leave_the_choice_to_the_window_manager() {
        for s in ["", "-1", "DP-3", "1.5"] {
            assert_eq!(parse(s), None, "input {s:?}");
        }
    }
}

#[cfg(test)]
mod tests {
    use super::parse_background_color as parse;

    #[test]
    fn six_digit_hex_is_opaque() {
        assert_eq!(
            parse("8f8f8f"),
            Some(egui::Color32::from_rgb(143, 143, 143))
        );
        assert_eq!(parse("#0b0e0f"), Some(egui::Color32::from_rgb(11, 14, 15)));
    }

    #[test]
    fn eight_digit_hex_carries_straight_alpha() {
        // An explicit ...ff must land on exactly the same colour as the
        // six-digit form — nothing may read it as near-opaque and drag the
        // window onto the transparency path.
        assert_eq!(parse("8f8f8fff"), parse("8f8f8f"));
        let half = parse("8f8f8f80").expect("well-formed");
        assert_eq!(half.to_srgba_unmultiplied(), [143, 143, 143, 128]);
    }

    #[test]
    fn absent_and_malformed_both_fall_back() {
        // "\u{e9}\u{e9}\u{e9}" is three chars but six *bytes*: it passes the
        // length check and would panic on a byte-indexed slice, so it is the
        // case the ascii-hexdigit guard exists for.
        for s in [
            "",
            "8f8f8",
            "8f8f8f0",
            "8f8f8f0ff",
            "not-a-colour",
            "8f8f8g",
            "\u{e9}\u{e9}\u{e9}",
        ] {
            assert_eq!(parse(s), None, "input {s:?}");
        }
    }
}
