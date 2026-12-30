use crate::fffi::common::{FffiError, FffiResult};

/// Dense block map: all block data in a single contiguous slab, indexed by
/// a flat `Vec<(u32, u32)>` of (offset, length) pairs. Lookup is a single
/// multiply-add — no hashing, no pointer chasing.
///
/// Use for tables where every (row, col) cell is populated.
/// Falls back gracefully for sparse data (unpopulated cells return empty slices).
pub struct DenseBlockMap {
    /// Contiguous slab holding all block opcode bytes.
    slab: Vec<u8>,
    /// Flat index: `entries[row * col_count + col] = (offset, length)` into slab.
    /// (0, 0) means no block at this position.
    entries: Vec<(u32, u32)>,
    col_count: usize,
}

impl DenseBlockMap {
    /// Look up block data for (row, col). Returns empty slice if not populated.
    #[inline(always)]
    pub fn get(&self, row: u64, col: u32) -> &[u8] {
        let col = col as usize;
        if col >= self.col_count {
            return &[];
        }
        let Some(idx) = usize::try_from(row)
            .ok()
            .and_then(|r| r.checked_mul(self.col_count))
            .and_then(|base| base.checked_add(col))
        else {
            return &[];
        };
        if idx < self.entries.len() {
            let (off, len) = self.entries[idx];
            if len > 0 {
                return &self.slab[off as usize..(off + len) as usize];
            }
        }
        &[]
    }
}

/// Lightweight replay reader that reuses its buffer across calls.
/// After the first frame, `load()` is a memcpy into existing capacity — zero allocations.
struct ReplayReader {
    buf: Vec<u8>,
    pos: usize,
}

impl ReplayReader {
    fn new() -> Self {
        Self {
            buf: Vec::new(),
            pos: 0,
        }
    }

    /// Copy block data into the reusable buffer and reset read position.
    /// If `self.buf` already has enough capacity (from a prior replay),
    /// this is a plain memcpy with no allocation.
    fn load(&mut self, data: &[u8]) {
        self.buf.clear();
        self.buf.extend_from_slice(data);
        self.pos = 0;
    }

    #[inline(always)]
    fn read_exact(&mut self, out: &mut [u8]) -> Result<(), std::io::Error> {
        let end = self.pos + out.len();
        if end > self.buf.len() {
            return Err(std::io::Error::from(std::io::ErrorKind::UnexpectedEof));
        }
        out.copy_from_slice(&self.buf[self.pos..end]);
        self.pos = end;
        Ok(())
    }

    // The Result is what `read_active` needs to treat this overlay and the
    // pipe's `std::io::Read` as one shape; reading a slice cannot fail.
    #[allow(clippy::unnecessary_wraps)]
    #[inline(always)]
    fn read(&mut self, out: &mut [u8]) -> Result<usize, std::io::Error> {
        let available = self.buf.len() - self.pos;
        let n = std::cmp::min(out.len(), available);
        out[..n].copy_from_slice(&self.buf[self.pos..self.pos + n]);
        self.pos += n;
        Ok(n)
    }
}

/// Bytes read per block by the slice readers: large enough that the reads
/// under it are bulk copies, small enough to stay in cache while its elements
/// are decoded. A multiple of every element width.
const SLICE_BLOCK_BYTES: usize = 64 * 1024;

/// The largest single length-prefixed field (a string, a slice, a deferred
/// block) the reader accepts, in bytes. Every such field is preceded by a
/// `u32` length the peer chose, and the reader allocates that much before
/// reading it; a stream that has lost its place reads arbitrary bytes as a
/// length — up to 4 GiB per field, times the element width for a slice — and
/// would end the process in an allocation failure rather than an error. The
/// bound is set at the largest field the Go side can usefully send: an image's
/// pixels travel as one `u32` per pixel, and 1 GiB is a 16384 × 16384 image,
/// the largest texture side GPUs commonly offer (larger ones are refused as
/// textures anyway).
pub const MAX_FIELD_BYTES: usize = 1024 * 1024 * 1024;

/// How many elements a reader reserves up front for a count the peer sent;
/// a larger count still reads, growing the vector as its elements arrive.
const PREALLOC_ELEMENTS_MAX: usize = 4096;

/// `len` elements of `width` bytes, or [`FffiError::FieldTooLarge`] when that
/// exceeds [`MAX_FIELD_BYTES`].
#[inline(always)]
fn check_field_len(len: usize, width: usize) -> FffiResult<usize> {
    let bytes = (len as u64).saturating_mul(width as u64);
    if bytes > MAX_FIELD_BYTES as u64 {
        return Err(FffiError::FieldTooLarge(bytes, MAX_FIELD_BYTES));
    }
    Ok(len)
}

pub struct ImZeroFffiIo<R: std::io::BufRead, W: std::io::Write> {
    pub r: R,
    pub w: W,
    pub written_bytes_count: usize,
    pub read_bytes_count: usize,
    pub flush_count: usize,

    /// Pool of replay readers, indexed by nesting depth.
    /// Readers beyond `replay_depth` are inactive but retain their buffer
    /// allocations for reuse in future frames — this is the key optimization.
    replay_readers: Vec<ReplayReader>,
    /// Current nesting depth (0 = reading from pipe, 1+ = replaying).
    replay_depth: usize,
    /// Stack of saved `read_bytes_count` values, one per active replay level.
    /// Restored in `end_replay()` so replay reads don't inflate pipe accounting.
    replay_saved_read_bytes_counts: Vec<usize>,
    /// Set while a capture replay runs (ADR-0281 §SD5): every write and
    /// flush toward the server fails.
    pub capture_replay: bool,
    /// Deferred blocks read or skipped so far, monotonic. A window tree
    /// (ADR-0301) compares it with the blocks replayed to say how many
    /// parts of a message were not drawn.
    pub deferred_blocks_read: u64,
    /// The block the slice readers read through; kept so that a slice costs
    /// no allocation beyond its own vector. Empty until the first slice.
    slice_block: Vec<u8>,
}
impl<R: std::io::BufRead, W: std::io::Write> ImZeroFffiIo<R, W> {
    pub fn new(r: R, w: W) -> Self {
        Self {
            r,
            w,
            written_bytes_count: 0,
            read_bytes_count: 0,
            flush_count: 0,
            replay_readers: Vec::new(),
            replay_depth: 0,
            replay_saved_read_bytes_counts: Vec::new(),
            capture_replay: false,
            deferred_blocks_read: 0,
            slice_block: Vec::new(),
        }
    }
    pub fn reset_counts(&mut self) {
        self.written_bytes_count = 0;
        self.read_bytes_count = 0;
        self.flush_count = 0;
    }

    // =========================================================================
    // Deferred block replay support
    // =========================================================================

    /// Returns true if we are currently replaying a deferred block.
    #[inline(always)]
    pub fn is_replaying(&self) -> bool {
        self.replay_depth > 0
    }

    /// Push an overlay reader to replay a deferred opcode block.
    /// Supports nesting: multiple `begin_replay` calls stack, each `end_replay` pops one.
    /// Saves `read_bytes_count` so replay reads don't pollute pipe accounting.
    ///
    /// On the first call at a given depth, allocates a `ReplayReader` + buffer.
    /// On subsequent calls at the same depth, reuses the existing reader and
    /// its buffer capacity — the `load()` call is a memcpy, not an allocation.
    pub fn begin_replay(&mut self, block: &[u8]) {
        self.replay_saved_read_bytes_counts.push(self.read_bytes_count);
        let depth = self.replay_depth;
        if depth < self.replay_readers.len() {
            // Reuse existing reader at this depth — zero allocation
            self.replay_readers[depth].load(block);
        } else {
            // First time at this depth — allocate reader (once per depth level)
            let mut reader = ReplayReader::new();
            reader.load(block);
            self.replay_readers.push(reader);
        }
        self.replay_depth += 1;
    }

    /// Bytes left in the innermost replay reader; 0 when not replaying.
    pub fn replay_remaining(&self) -> usize {
        match self.replay_depth {
            0 => 0,
            d => {
                let r = &self.replay_readers[d - 1];
                r.buf.len() - r.pos
            }
        }
    }

    /// The position in the outermost replay's bytes while reading at that
    /// level, and `None` at any other: a window tree (ADR-0301) places each
    /// top-level message of a capture replay in the stream it replays.
    pub fn replay_position(&self) -> Option<usize> {
        (self.replay_depth == 1).then(|| self.replay_readers[0].pos)
    }

    /// Pop the top overlay reader, restoring the previous replay level (or pipe).
    /// The reader is NOT deallocated — its buffer stays for reuse next frame.
    /// Restores `read_bytes_count` to its pre-replay value.
    pub fn end_replay(&mut self) {
        assert!(
            self.replay_depth > 0,
            "end_replay without matching begin_replay"
        );
        self.replay_depth -= 1;
        self.read_bytes_count = self
            .replay_saved_read_bytes_counts
            .pop()
            .expect("end_replay without matching begin_replay");
    }

    // =========================================================================
    // Internal: active reader dispatch
    // =========================================================================

    /// Read exact bytes from the active reader (replay overlay or pipe).
    #[inline(always)]
    fn read_exact_active(&mut self, buf: &mut [u8]) -> Result<(), FffiError> {
        self.read_bytes_count += buf.len();
        if self.replay_depth > 0 {
            self.replay_readers[self.replay_depth - 1].read_exact(buf)?;
        } else {
            self.r.read_exact(buf)?;
        }
        Ok(())
    }

    /// Read from the active reader (replay overlay or pipe).
    /// Returns the number of bytes read.
    #[inline(always)]
    fn read_active(&mut self, buf: &mut [u8]) -> Result<usize, std::io::Error> {
        if self.replay_depth > 0 {
            self.replay_readers[self.replay_depth - 1].read(buf)
        } else {
            self.r.read(buf)
        }
    }

    // =========================================================================
    // Write methods (unchanged)
    // =========================================================================

    pub fn flush(&mut self) -> Result<(), FffiError> {
        if self.capture_replay {
            return Err(FffiError::WriteDuringCaptureReplay(0));
        }
        self.flush_count += 1;
        self.w.flush()?;
        Ok(())
    }
    pub fn write_all(&mut self, buf: &[u8]) -> Result<(), FffiError> {
        if self.capture_replay {
            return Err(FffiError::WriteDuringCaptureReplay(buf.len()));
        }
        self.w.write_all(buf)?;
        self.written_bytes_count += buf.len();
        Ok(())
    }
    pub fn write_plain_u8(&mut self, v: u8) -> Result<(), FffiError> {
        let buffer = [v];
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_u16(&mut self, v: u16) -> Result<(), FffiError> {
        let buffer = v.to_le_bytes();
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_u32(&mut self, v: u32) -> Result<(), FffiError> {
        let buffer = v.to_le_bytes();
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_u64(&mut self, v: u64) -> Result<(), FffiError> {
        let buffer = v.to_le_bytes();
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_i8(&mut self, v: i8) -> Result<(), FffiError> {
        let buffer = v.to_le_bytes();
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_i16(&mut self, v: i16) -> Result<(), FffiError> {
        let buffer = v.to_le_bytes();
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_i32(&mut self, v: i32) -> Result<(), FffiError> {
        let buffer = v.to_le_bytes();
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_i64(&mut self, v: i64) -> Result<(), FffiError> {
        let buffer = v.to_le_bytes();
        self.write_all(&buffer)?;
        Ok(())
    }
    pub fn write_plain_s(&mut self, v: String) -> Result<(), FffiError> {
        let l = v.len();
        self.write_plain_u32(l as u32)?;
        if l > 0 {
            self.write_all(v.as_bytes())?;
        }
        Ok(())
    }
    #[inline(always)]
    fn write_plain_h<T>(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = T>,
        mut write_elem: impl FnMut(&mut Self, T) -> Result<(), FffiError>,
    ) -> Result<(), FffiError> {
        self.write_plain_u32(len as u32)?;
        let mut actual = 0usize;
        for e in it {
            write_elem(self, e)?;
            actual += 1;
        }
        if actual != len {
            return Err(FffiError::SliceLengthMismatch {
                expected: len,
                actual,
            });
        }
        Ok(())
    }
    pub fn write_plain_bh(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = bool>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_b)
    }
    pub fn write_plain_u16h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = u16>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_u16)
    }
    pub fn write_plain_u32h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = u32>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_u32)
    }
    pub fn write_plain_u64h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = u64>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_u64)
    }
    /// Writes a byte slice as `write_plain_u8h` does — a u32 length, then
    /// the bytes — in one write.
    pub fn write_plain_u8_slice(&mut self, v: &[u8]) -> Result<(), FffiError> {
        self.write_plain_u32(v.len() as u32)?;
        self.write_all(v)
    }
    pub fn write_plain_u8h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = u8>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_u8)
    }
    pub fn write_plain_i8h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = i8>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_i8)
    }
    pub fn write_plain_i16h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = i16>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_i16)
    }
    pub fn write_plain_i32h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = i32>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_i32)
    }
    pub fn write_plain_f32h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = f32>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_f32)
    }
    pub fn write_plain_f64h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = f64>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_f64)
    }
    pub fn write_plain_i64h(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = i64>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_i64)
    }
    pub fn write_plain_sh(
        &mut self,
        len: usize,
        it: impl IntoIterator<Item = String>,
    ) -> Result<(), FffiError> {
        self.write_plain_h(len, it, Self::write_plain_s)
    }
    pub fn write_plain_f32(&mut self, v: f32) -> Result<(), FffiError> {
        self.write_plain_u32(v.to_bits())
    }
    pub fn write_plain_f64(&mut self, v: f64) -> Result<(), FffiError> {
        self.write_plain_u64(v.to_bits())
    }
    pub fn write_plain_b(&mut self, v: bool) -> Result<(), FffiError> {
        self.write_plain_u8(u8::from(v))
    }

    // =========================================================================
    // Read methods (updated to use active reader dispatch)
    // =========================================================================

    pub fn read_plain_u8(&mut self) -> FffiResult<u8> {
        let mut buffer: [u8; 1] = [0; 1];
        self.read_exact_active(&mut buffer)?;
        Ok(u8::from_le_bytes(buffer))
    }
    pub fn read_plain_u16(&mut self) -> FffiResult<u16> {
        let mut buffer: [u8; 2] = [0; 2];
        self.read_exact_active(&mut buffer)?;
        Ok(u16::from_le_bytes(buffer))
    }
    pub fn read_plain_u32(&mut self) -> FffiResult<u32> {
        let mut buffer: [u8; 4] = [0; 4];
        self.read_exact_active(&mut buffer)?;
        Ok(u32::from_le_bytes(buffer))
    }
    pub fn read_plain_u64(&mut self) -> FffiResult<u64> {
        let mut buffer: [u8; 8] = [0; 8];
        self.read_exact_active(&mut buffer)?;
        Ok(u64::from_le_bytes(buffer))
    }
    pub fn read_plain_i8(&mut self) -> FffiResult<i8> {
        let mut buffer: [u8; 1] = [0; 1];
        self.read_exact_active(&mut buffer)?;
        Ok(i8::from_le_bytes(buffer))
    }
    pub fn read_plain_i16(&mut self) -> FffiResult<i16> {
        let mut buffer: [u8; 2] = [0; 2];
        self.read_exact_active(&mut buffer)?;
        Ok(i16::from_le_bytes(buffer))
    }
    pub fn read_plain_i32(&mut self) -> FffiResult<i32> {
        let mut buffer: [u8; 4] = [0; 4];
        self.read_exact_active(&mut buffer)?;
        Ok(i32::from_le_bytes(buffer))
    }
    pub fn read_plain_i64(&mut self) -> FffiResult<i64> {
        let mut buffer: [u8; 8] = [0; 8];
        self.read_exact_active(&mut buffer)?;
        Ok(i64::from_le_bytes(buffer))
    }
    pub fn read_plain_f32(&mut self) -> FffiResult<f32> {
        let u = self.read_plain_u32()?;
        Ok(f32::from_bits(u))
    }
    pub fn read_plain_f64(&mut self) -> FffiResult<f64> {
        let u = self.read_plain_u64()?;
        Ok(f64::from_bits(u))
    }
    /// Read a slice length prefix. The Go marshaller writes a nil slice as
    /// the sentinel `u32::MAX` (`Marshaller.WriteNilSlice`); the Rust side
    /// has no nil/empty distinction, so the sentinel reads as length 0.
    /// Taking it as a real length would ask `Vec::with_capacity` for ~4G
    /// elements and consume the pipe past the frame.
    #[inline(always)]
    pub fn read_slice_len(&mut self) -> FffiResult<usize> {
        let len = self.read_plain_u32()?;
        if len == u32::MAX {
            return Ok(0);
        }
        Ok(len as usize)
    }
    pub fn read_plain_s(&mut self) -> FffiResult<String> {
        let len_offset = self.read_bytes_count;
        let len = self.read_plain_u32()?;
        let len = if len == u32::MAX { 0 } else { len };
        check_field_len(len as usize, 1)?;
        let body_offset = self.read_bytes_count;
        let mut buffer: Vec<u8> = vec![0; len as usize];
        // read_bytes_count already updated by read_plain_u32 above;
        // now account for the string body bytes
        self.read_bytes_count += len as usize;
        if self.replay_depth > 0 {
            self.replay_readers[self.replay_depth - 1].read_exact(&mut buffer)?;
        } else {
            self.r.read_exact(&mut buffer)?;
        }
        match String::from_utf8(buffer) {
            Ok(s) => Ok(s),
            Err(e) => {
                // Non-UTF-8 string on the wire. The Go-side encoder treats
                // `string` as raw bytes — if a cell value came from an Arrow
                // column whose contents aren't valid UTF-8 (e.g. a Binary
                // column formatted via `ValueStr` instead of hex, or a
                // String column carrying raw bytes), those bytes end up
                // here. Log the offending bytes so the operator can match
                // them against the source column, then return a lossy
                // decoded String so the FFFI wire stays in sync (returning
                // Err would propagate through a `let _ =
                // self.interpret_outer(...)` closure and desync the pipe).
                let bad = e.as_bytes();
                let preview_len = bad.len().min(64);
                let hex_preview: String = bad[..preview_len]
                    .iter()
                    .map(|b| format!("{b:02x}"))
                    .collect::<Vec<_>>()
                    .join(" ");
                let ascii_preview: String = bad[..preview_len]
                    .iter()
                    .map(|&b| {
                        if (0x20..0x7f).contains(&b) {
                            b as char
                        } else {
                            '·'
                        }
                    })
                    .collect();
                tracing::error!(
                    str_len = len,
                    str_len_offset = len_offset,
                    str_body_offset = body_offset,
                    str_bytes_hex = %hex_preview,
                    str_bytes_ascii = %ascii_preview,
                    truncated = bad.len() > preview_len,
                    utf8_error = %e.utf8_error(),
                    "read_plain_s: non-UTF-8 bytes on wire — substituting replacement chars and \
                     continuing so the protocol stays in sync. The Go-side encoder wrote raw \
                     bytes where a UTF-8 string was expected; fix the source column (most \
                     often an Arrow type whose `*.Value()` / `ValueStr()` returned binary \
                     content that wasn't routed through hex encoding)."
                );
                Ok(String::from_utf8_lossy(bad).into_owned())
            }
        }
    }
    /// Read a slice of fixed-width little-endian elements in blocks rather
    /// than one element at a time. An element-wise loop pays a `read_exact`
    /// and its bookkeeping per element, which for a pixel slice of an image
    /// was about half of this process's time while the image was being
    /// replaced (doc/trials/image-upload-cost). The block goes through a
    /// buffer kept on the reader, so a large slice costs no second allocation
    /// of its own size; `decode` turns one element's bytes into its value and
    /// is what keeps the wire little-endian on any target.
    #[inline(always)]
    fn read_plain_le_h<T, const N: usize>(
        &mut self,
        decode: impl Fn([u8; N]) -> T,
    ) -> FffiResult<Vec<T>> {
        let len = check_field_len(self.read_slice_len()?, N)?;
        let mut v = Vec::with_capacity(len);
        let mut block = std::mem::take(&mut self.slice_block);
        block.resize(SLICE_BLOCK_BYTES, 0);
        let mut left = len;
        let mut res = Ok(());
        while left > 0 {
            let n = left.min(SLICE_BLOCK_BYTES / N);
            let bytes = &mut block[..n * N];
            res = self.read_exact_active(bytes);
            if res.is_err() {
                break;
            }
            v.extend(bytes.chunks_exact(N).map(|c| {
                let mut e = [0u8; N];
                e.copy_from_slice(c);
                decode(e)
            }));
            left -= n;
        }
        self.slice_block = block;
        res?;
        Ok(v)
    }
    pub fn read_plain_f32h(&mut self) -> FffiResult<Vec<f32>> {
        self.read_plain_le_h(f32::from_le_bytes)
    }
    pub fn read_plain_f64h(&mut self) -> FffiResult<Vec<f64>> {
        self.read_plain_le_h(f64::from_le_bytes)
    }
    pub fn read_plain_u64h(&mut self) -> FffiResult<Vec<u64>> {
        self.read_plain_le_h(u64::from_le_bytes)
    }
    pub fn read_plain_i64h(&mut self) -> FffiResult<Vec<i64>> {
        self.read_plain_le_h(i64::from_le_bytes)
    }
    pub fn read_plain_u32h(&mut self) -> FffiResult<Vec<u32>> {
        self.read_plain_le_h(u32::from_le_bytes)
    }
    pub fn read_plain_i32h(&mut self) -> FffiResult<Vec<i32>> {
        self.read_plain_le_h(i32::from_le_bytes)
    }
    pub fn read_plain_u16h(&mut self) -> FffiResult<Vec<u16>> {
        self.read_plain_le_h(u16::from_le_bytes)
    }
    pub fn read_plain_i16h(&mut self) -> FffiResult<Vec<i16>> {
        self.read_plain_le_h(i16::from_le_bytes)
    }
    pub fn read_plain_u8h(&mut self) -> FffiResult<Vec<u8>> {
        let len = check_field_len(self.read_slice_len()?, 1)?;
        let mut v = vec![0u8; len];
        self.read_exact_active(&mut v)?;
        Ok(v)
    }
    pub fn read_plain_i8h(&mut self) -> FffiResult<Vec<i8>> {
        let raw = self.read_plain_u8h()?;
        Ok(raw.into_iter().map(|b| b as i8).collect())
    }
    pub fn read_plain_bh(&mut self) -> FffiResult<Vec<bool>> {
        let raw = self.read_plain_u8h()?;
        Ok(raw.into_iter().map(|b| b != 0).collect())
    }
    pub fn read_plain_sh(&mut self) -> FffiResult<Vec<String>> {
        // Each element carries at least its own 4-byte length.
        let len = check_field_len(self.read_slice_len()?, 4)?;
        let mut v = Vec::with_capacity(len.min(PREALLOC_ELEMENTS_MAX));
        for _ in 0..len {
            v.push(self.read_plain_s()?);
        }
        Ok(v)
    }
    pub fn read_plain_b(&mut self) -> FffiResult<bool> {
        let v = self.read_plain_u8()?;
        Ok(v != 0)
    }
    pub fn skip(&mut self, skip: usize) -> FffiResult<()> {
        // see https://github.com/rust-lang/rust/issues/53294
        if skip == 0 {
            return Ok(());
        }

        let mut buf = [0u8; 1024];
        let mut total = 0;
        while total < skip {
            let len = std::cmp::min(skip - total, buf.len());
            match self.read_active(&mut buf[..len]) {
                Ok(0) => break,
                Ok(n) => {
                    total += n;
                    self.read_bytes_count += n;
                }
                Err(ref e) if e.kind() == std::io::ErrorKind::Interrupted => {}
                Err(e) => return Err(FffiError::Io(e)),
            }
            debug_assert!(total <= skip, "skip loop read past the frame end");
        }
        Ok(())
    }

    // =========================================================================
    // Deferred block map deserialization helpers
    // =========================================================================

    /// Read a deferred block map with key type (u64, u32) from the active reader.
    ///
    /// Wire format:
    ///   u32: `block_count`
    ///   for each block:
    ///     u64: `key_part_0`
    ///     u32: `key_part_1`
    ///     u32: `block_byte_length`
    ///     [u8; `block_byte_length`]: raw opcodes
    pub fn read_deferred_block_map_u64_u32(
        &mut self,
    ) -> FffiResult<std::collections::HashMap<(u64, u32), Vec<u8>>> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        let mut map = std::collections::HashMap::with_capacity(count.min(PREALLOC_ELEMENTS_MAX));
        for _ in 0..count {
            let key_0 = self.read_plain_u64()?;
            let key_1 = self.read_plain_u32()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            let mut buf = vec![0u8; buf_len];
            self.read_exact_active(&mut buf)?;
            map.insert((key_0, key_1), buf);
        }
        Ok(map)
    }

    /// Read a deferred block map with key type (u64, u32) into a dense flat layout.
    ///
    /// Same wire format as `read_deferred_block_map_u64_u32`, but stores all block
    /// data in a single contiguous slab with O(1) indexed lookup instead of a `HashMap`.
    /// `num_rows` and `col_count` define the flat index dimensions.
    ///
    /// For a 10k x 3 table this eliminates:
    ///   - 30,000 individual `Vec<u8>` allocations (one slab instead)
    ///   - `HashMap` bucket array + entry overhead
    ///   - `SipHash` computation per lookup
    pub fn read_deferred_block_map_dense_u64_u32(
        &mut self,
        num_rows: u64,
        col_count: usize,
    ) -> FffiResult<DenseBlockMap> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        let total = usize::try_from(num_rows)
            .ok()
            .and_then(|r| r.checked_mul(col_count))
            .ok_or(FffiError::FieldTooLarge(u64::MAX, MAX_FIELD_BYTES))?;
        check_field_len(total, std::mem::size_of::<(u32, u32)>())?;
        let mut entries = vec![(0u32, 0u32); total];
        // Pre-size slab: average ~40 bytes per block is a reasonable estimate.
        // extend_from_slice will grow if needed, but this avoids most reallocations.
        let mut slab = Vec::with_capacity(count.min(PREALLOC_ELEMENTS_MAX) * 40);
        for _ in 0..count {
            let row = self.read_plain_u64()?;
            let col = self.read_plain_u32()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            let new_slab_len = slab
                .len()
                .checked_add(buf_len)
                .ok_or(FffiError::SerializedSizeOverflow(usize::MAX))?;
            if u32::try_from(new_slab_len).is_err() {
                return Err(FffiError::SerializedSizeOverflow(new_slab_len));
            }
            let offset = slab.len() as u32;
            slab.resize(new_slab_len, 0u8);
            self.read_exact_active(&mut slab[offset as usize..new_slab_len])?;
            let col_usize = col as usize;
            if col_usize < col_count
                && let Some(idx) = usize::try_from(row)
                    .ok()
                    .and_then(|r| r.checked_mul(col_count))
                    .and_then(|base| base.checked_add(col_usize))
                && idx < total
            {
                entries[idx] = (offset, buf_len as u32);
            }
        }
        Ok(DenseBlockMap {
            slab,
            entries,
            col_count,
        })
    }

    /// Skip a deferred block map with key type (u64, u32) without deserializing.
    pub fn skip_deferred_block_map_u64_u32(&mut self) -> FffiResult<()> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        for _ in 0..count {
            let _key_0 = self.read_plain_u64()?;
            let _key_1 = self.read_plain_u32()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            self.skip(buf_len)?;
        }
        Ok(())
    }

    /// Read a deferred block map with key type (u32, u32) from the active reader.
    pub fn read_deferred_block_map_u32_u32(
        &mut self,
    ) -> FffiResult<std::collections::HashMap<(u32, u32), Vec<u8>>> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        let mut map = std::collections::HashMap::with_capacity(count.min(PREALLOC_ELEMENTS_MAX));
        for _ in 0..count {
            let key_0 = self.read_plain_u32()?;
            let key_1 = self.read_plain_u32()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            let mut buf = vec![0u8; buf_len];
            self.read_exact_active(&mut buf)?;
            map.insert((key_0, key_1), buf);
        }
        Ok(map)
    }

    /// Skip a deferred block map with key type (u32, u32) without deserializing.
    pub fn skip_deferred_block_map_u32_u32(&mut self) -> FffiResult<()> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        for _ in 0..count {
            let _key_0 = self.read_plain_u32()?;
            let _key_1 = self.read_plain_u32()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            self.skip(buf_len)?;
        }
        Ok(())
    }

    /// Read a deferred block map with key type (u32) from the active reader.
    pub fn read_deferred_block_map_u32(
        &mut self,
    ) -> FffiResult<std::collections::HashMap<u32, Vec<u8>>> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        let mut map = std::collections::HashMap::with_capacity(count.min(PREALLOC_ELEMENTS_MAX));
        for _ in 0..count {
            let key = self.read_plain_u32()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            let mut buf = vec![0u8; buf_len];
            self.read_exact_active(&mut buf)?;
            map.insert(key, buf);
        }
        Ok(map)
    }

    /// Skip a deferred block map with key type (u32) without deserializing.
    pub fn skip_deferred_block_map_u32(&mut self) -> FffiResult<()> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        for _ in 0..count {
            let _key = self.read_plain_u32()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            self.skip(buf_len)?;
        }
        Ok(())
    }

    /// Read a deferred block map with key type (u64) from the active reader.
    pub fn read_deferred_block_map_u64(
        &mut self,
    ) -> FffiResult<std::collections::HashMap<u64, Vec<u8>>> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        let mut map = std::collections::HashMap::with_capacity(count.min(PREALLOC_ELEMENTS_MAX));
        for _ in 0..count {
            let key = self.read_plain_u64()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            let mut buf = vec![0u8; buf_len];
            self.read_exact_active(&mut buf)?;
            map.insert(key, buf);
        }
        Ok(map)
    }

    /// Skip a deferred block map with key type (u64) without deserializing.
    pub fn skip_deferred_block_map_u64(&mut self) -> FffiResult<()> {
        let count = self.read_plain_u32()? as usize;
        self.deferred_blocks_read += count as u64;
        for _ in 0..count {
            let _key = self.read_plain_u64()?;
            let buf_len = check_field_len(self.read_plain_u32()? as usize, 1)?;
            self.skip(buf_len)?;
        }
        Ok(())
    }
    /// Read exact bytes from the active reader into the provided buffer.
    /// Public alias for `read_exact_active` — used by generated code.
    #[inline(always)]
    pub fn read_exact(&mut self, buf: &mut [u8]) -> FffiResult<()> {
        self.read_exact_active(buf)
    }
    /// Alias for `skip` — used by generated code.
    #[inline(always)]
    pub fn skip_bytes(&mut self, n: usize) -> FffiResult<()> {
        self.skip(n)
    }
}

#[cfg(test)]
mod tests {
    use super::ImZeroFffiIo;

    fn io_over(bytes: Vec<u8>) -> ImZeroFffiIo<std::io::Cursor<Vec<u8>>, Vec<u8>> {
        ImZeroFffiIo::new(std::io::Cursor::new(bytes), Vec::new())
    }

    /// A nil Go slice arrives as the `u32::MAX` length sentinel; every
    /// slice reader must take it as empty and leave the following bytes
    /// on the wire.
    #[test]
    fn nil_slice_sentinel_reads_as_empty() {
        let mut wire = Vec::new();
        for _ in 0..8 {
            wire.extend_from_slice(&u32::MAX.to_le_bytes());
        }
        wire.extend_from_slice(&0xdead_beef_u32.to_le_bytes());
        let mut io = io_over(wire);
        assert!(io.read_plain_f32h().unwrap().is_empty());
        assert!(io.read_plain_f64h().unwrap().is_empty());
        assert!(io.read_plain_u64h().unwrap().is_empty());
        assert!(io.read_plain_i64h().unwrap().is_empty());
        assert!(io.read_plain_u32h().unwrap().is_empty());
        assert!(io.read_plain_u8h().unwrap().is_empty());
        assert!(io.read_plain_sh().unwrap().is_empty());
        assert!(io.read_plain_s().unwrap().is_empty());
        assert_eq!(io.read_plain_u32().unwrap(), 0xdead_beef);
        assert_eq!(io.read_bytes_count, 9 * 4);
    }

    #[test]
    fn non_nil_slice_reads_its_elements() {
        let mut wire = Vec::new();
        wire.extend_from_slice(&2u32.to_le_bytes());
        wire.extend_from_slice(&7u64.to_le_bytes());
        wire.extend_from_slice(&9u64.to_le_bytes());
        let mut io = io_over(wire);
        assert_eq!(io.read_plain_u64h().unwrap(), vec![7, 9]);
    }

    /// The slice readers go through a block of `SLICE_BLOCK_BYTES`; a slice
    /// shorter than a block, exactly one, one element over and several blocks
    /// long must all come back whole, in order, and leave the wire at the
    /// byte after them.
    #[test]
    fn slices_read_whole_across_block_boundaries() {
        let per_block = super::SLICE_BLOCK_BYTES / 4;
        for len in [
            0,
            1,
            per_block - 1,
            per_block,
            per_block + 1,
            3 * per_block + 7,
        ] {
            let mut wire = Vec::new();
            wire.extend_from_slice(&(len as u32).to_le_bytes());
            for i in 0..len as u32 {
                wire.extend_from_slice(&i.wrapping_mul(0x9e37_79b9).to_le_bytes());
            }
            wire.extend_from_slice(&0xdead_beef_u32.to_le_bytes());
            let mut io = io_over(wire);
            let got = io.read_plain_u32h().unwrap();
            assert_eq!(got.len(), len);
            assert!(
                got.iter().enumerate().all(|(i, &v)| v == (i as u32).wrapping_mul(0x9e37_79b9)),
                "u32 slice of {len} elements came back changed"
            );
            assert_eq!(io.read_plain_u32().unwrap(), 0xdead_beef);
            assert_eq!(io.read_bytes_count, 4 + 4 * len + 4);
        }
    }

    /// Every element type decodes little-endian and bit-exactly: negative
    /// integers, a NaN with a payload and signed zero included.
    #[test]
    fn slice_elements_decode_bit_exactly() {
        let f32s = [1.5f32, -0.0, f32::from_bits(0x7fc0_1234), f32::MIN_POSITIVE];
        let f64s = [-2.25f64, f64::from_bits(0x7ff8_0000_0000_beef), f64::MAX];
        let u64s = [0u64, u64::MAX, 0x0102_0304_0506_0708];
        let i64s = [i64::MIN, -1, 42];
        let mut wire = Vec::new();
        wire.extend_from_slice(&(f32s.len() as u32).to_le_bytes());
        for v in &f32s {
            wire.extend_from_slice(&v.to_le_bytes());
        }
        wire.extend_from_slice(&(f64s.len() as u32).to_le_bytes());
        for v in &f64s {
            wire.extend_from_slice(&v.to_le_bytes());
        }
        wire.extend_from_slice(&(u64s.len() as u32).to_le_bytes());
        for v in &u64s {
            wire.extend_from_slice(&v.to_le_bytes());
        }
        wire.extend_from_slice(&(i64s.len() as u32).to_le_bytes());
        for v in &i64s {
            wire.extend_from_slice(&v.to_le_bytes());
        }
        let mut io = io_over(wire);
        let bits32 = |v: &[f32]| v.iter().map(|x| x.to_bits()).collect::<Vec<_>>();
        let bits64 = |v: &[f64]| v.iter().map(|x| x.to_bits()).collect::<Vec<_>>();
        assert_eq!(bits32(&io.read_plain_f32h().unwrap()), bits32(&f32s));
        assert_eq!(bits64(&io.read_plain_f64h().unwrap()), bits64(&f64s));
        assert_eq!(io.read_plain_u64h().unwrap(), u64s);
        assert_eq!(io.read_plain_i64h().unwrap(), i64s);
    }

    /// A slice whose elements end before its length says they do is an
    /// error, as it was element by element, not a short vector.
    #[test]
    fn truncated_slice_is_an_error() {
        let mut wire = Vec::new();
        wire.extend_from_slice(&5u32.to_le_bytes());
        wire.extend_from_slice(&[0u8; 4 * 3 + 2]);
        assert!(io_over(wire).read_plain_u32h().is_err());
    }

    fn prefixed(len: u32) -> Vec<u8> {
        let mut wire = len.to_le_bytes().to_vec();
        wire.extend_from_slice(&[0u8; 16]);
        wire
    }

    fn too_large<T>(r: crate::fffi::common::FffiResult<T>) -> bool {
        matches!(r, Err(crate::fffi::common::FffiError::FieldTooLarge(..)))
    }

    /// A length prefix past `MAX_FIELD_BYTES` fails before anything is
    /// allocated: a stream that lost its place reads arbitrary bytes as
    /// lengths, and allocating them would abort the process.
    #[test]
    fn an_oversized_length_prefix_is_an_error() {
        let cap = super::MAX_FIELD_BYTES as u32;
        assert!(too_large(io_over(prefixed(cap + 1)).read_plain_s()));
        assert!(too_large(io_over(prefixed(cap + 1)).read_plain_u8h()));
        assert!(too_large(io_over(prefixed(cap / 8 + 1)).read_plain_u64h()));
        assert!(too_large(io_over(prefixed(cap / 4 + 1)).read_plain_f32h()));
        assert!(too_large(io_over(prefixed(cap / 4 + 1)).read_plain_sh()));
        // u32::MAX - 1, one short of the nil sentinel.
        assert!(too_large(io_over(prefixed(u32::MAX - 1)).read_plain_u32h()));

        let mut map = 1u32.to_le_bytes().to_vec();
        map.extend_from_slice(&7u64.to_le_bytes());
        map.extend_from_slice(&3u32.to_le_bytes());
        map.extend_from_slice(&(cap + 1).to_le_bytes());
        assert!(too_large(
            io_over(map.clone()).read_deferred_block_map_u64_u32()
        ));
        assert!(too_large(
            io_over(map.clone()).skip_deferred_block_map_u64_u32()
        ));
        assert!(too_large(
            io_over(map).read_deferred_block_map_dense_u64_u32(8, 4)
        ));
    }

    /// A length within the cap is not refused for its size: one the wire
    /// cannot back is the ordinary end-of-stream error.
    #[test]
    fn a_length_within_the_cap_reads_or_ends_the_stream() {
        let r = io_over(prefixed(1 << 20)).read_plain_u8h();
        assert!(
            matches!(r, Err(crate::fffi::common::FffiError::Io(_))),
            "{r:?}"
        );
        // A large string count reserves a bounded vector and then fails on
        // the missing elements.
        let r = io_over(prefixed(1 << 20)).read_plain_sh();
        assert!(
            matches!(r, Err(crate::fffi::common::FffiError::Io(_))),
            "{r:?}"
        );
        let mut wire = 3u32.to_le_bytes().to_vec();
        wire.extend_from_slice(b"abc");
        assert_eq!(io_over(wire).read_plain_s().unwrap(), "abc");
    }

    #[test]
    fn write_plain_h_rejects_mismatched_length() {
        let mut io = io_over(Vec::new());
        let err = io.write_plain_u32h(3, [1u32, 2]).unwrap_err();
        assert!(matches!(
            err,
            crate::fffi::common::FffiError::SliceLengthMismatch {
                expected: 3,
                actual: 2
            }
        ));
    }

    #[test]
    fn dense_block_map_rejects_out_of_range_col_without_aliasing() {
        let mut wire = Vec::new();
        wire.extend_from_slice(&2u32.to_le_bytes()); // count = 2
        // Entry 0: row 0, col 2 (out of bounds for col_count = 2 -> must NOT alias row 1, col 0)
        wire.extend_from_slice(&0u64.to_le_bytes());
        wire.extend_from_slice(&2u32.to_le_bytes());
        wire.extend_from_slice(&2u32.to_le_bytes());
        wire.extend_from_slice(&[0xAA, 0xBB]);
        // Entry 1: row 1, col 1 (valid)
        wire.extend_from_slice(&1u64.to_le_bytes());
        wire.extend_from_slice(&1u32.to_le_bytes());
        wire.extend_from_slice(&2u32.to_le_bytes());
        wire.extend_from_slice(&[0xCC, 0xDD]);

        let map = io_over(wire).read_deferred_block_map_dense_u64_u32(2, 2).unwrap();
        assert!(
            map.get(1, 0).is_empty(),
            "row 0 col 2 must not alias row 1 col 0"
        );
        assert!(
            map.get(0, 2).is_empty(),
            "col >= col_count must return empty"
        );
        assert_eq!(map.get(1, 1), &[0xCC, 0xDD]);
    }

    #[test]
    fn dense_block_map_overflow_is_an_error() {
        let wire = 0u32.to_le_bytes().to_vec();
        let r = io_over(wire).read_deferred_block_map_dense_u64_u32(u64::MAX, 2);
        assert!(too_large(r));
    }

    #[test]
    fn added_slice_codecs_round_trip() {
        let mut wio = io_over(Vec::new());
        wio.write_plain_bh(3, [true, false, true]).unwrap();
        wio.write_plain_u16h(2, [10u16, 65000]).unwrap();
        wio.write_plain_i8h(2, [-128i8, 127]).unwrap();
        wio.write_plain_i16h(2, [-32000i16, 32000]).unwrap();
        wio.write_plain_i32h(2, [-1_000_000i32, 1_000_000]).unwrap();
        let mut rio = io_over(wio.w);
        assert_eq!(rio.read_plain_bh().unwrap(), vec![true, false, true]);
        assert_eq!(rio.read_plain_u16h().unwrap(), vec![10, 65000]);
        assert_eq!(rio.read_plain_i8h().unwrap(), vec![-128, 127]);
        assert_eq!(rio.read_plain_i16h().unwrap(), vec![-32000, 32000]);
        assert_eq!(rio.read_plain_i32h().unwrap(), vec![-1_000_000, 1_000_000]);
    }
}
