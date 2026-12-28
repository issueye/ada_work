package tsxbc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/MoeForge/moejs/bytecode"
)

// Binary format for prebuilt MyGo TSX bytecode bundles (.moebc):
//
//	[6 bytes]  magic: "MOEBC\x01"
//	[4 bytes]  version (uint32 LE = 1)
//	[4 bytes]  CRC-32 (IEEE) of payload bytes
//	[payload]  entry path, module table (path + compiled *bytecode.Function +
//	           optional EarlyExports *bytecode.Function)
var moebcMagic = [6]byte{'M', 'O', 'E', 'B', 'C', 1}

const moebcVersion uint32 = 1

// Bundle is a precompiled TSX/TypeScript module graph ready to link and run
// directly on moejs/engine without parsing, transpiling, or compiling source.
type Bundle struct {
	Entry   string
	Modules map[string]*Module
}

// Module pairs a compiled module template with its optional EarlyExports
// variant (used only when an import cycle requires it).
type Module struct {
	Code  *bytecode.Function
	Early *bytecode.Function
	TS    bool
}

// EncodeBundle serializes a compiled Bundle into compact binary .moebc format.
// When stripSource is true, SourceInfo.Src is omitted while keeping filenames
// and LineTables so stack traces still report exact file:line:col locations.
func EncodeBundle(b *Bundle, stripSource bool) ([]byte, error) {
	if b == nil || b.Entry == "" || len(b.Modules) == 0 {
		return nil, errors.New("tsx: cannot encode empty bundle")
	}

	var payload bytes.Buffer
	w := &bcWriter{buf: &payload, stripSource: stripSource}

	w.writeString(b.Entry)

	names := make([]string, 0, len(b.Modules))
	for name := range b.Modules {
		names = append(names, name)
	}
	slices.Sort(names)

	w.writeUvarint(uint64(len(names)))
	for _, name := range names {
		cm := b.Modules[name]
		w.writeString(name)
		w.writeFunction(cm.Code)
		w.writeBool(cm.Early != nil)
		if cm.Early != nil {
			w.writeFunction(cm.Early)
		}
	}

	data := payload.Bytes()
	out := make([]byte, 0, len(moebcMagic)+8+len(data))
	out = append(out, moebcMagic[:]...)
	var hdr [8]byte
	binary.LittleEndian.PutUint32(hdr[0:4], moebcVersion)
	binary.LittleEndian.PutUint32(hdr[4:8], crc32.ChecksumIEEE(data))
	out = append(out, hdr[:]...)
	out = append(out, data...)
	return out, nil
}

// DecodeBundle decodes and verifies a .moebc binary bytecode bundle directly
// into immutable *bytecode.Function templates ready for engine.LinkModules.
func DecodeBundle(data []byte) (*Bundle, error) {
	if len(data) < len(moebcMagic)+8 {
		return nil, errors.New("tsx: invalid bytecode bundle (too short)")
	}
	if !bytes.Equal(data[:len(moebcMagic)], moebcMagic[:]) {
		return nil, errors.New("tsx: invalid bytecode bundle (bad magic)")
	}
	ver := binary.LittleEndian.Uint32(data[6:10])
	if ver != moebcVersion {
		return nil, fmt.Errorf("tsx: unsupported bytecode bundle version %d (want %d)", ver, moebcVersion)
	}
	wantCRC := binary.LittleEndian.Uint32(data[10:14])
	payload := data[14:]
	if gotCRC := crc32.ChecksumIEEE(payload); gotCRC != wantCRC {
		return nil, fmt.Errorf("tsx: bytecode bundle checksum mismatch (%08x != %08x)", gotCRC, wantCRC)
	}

	r := &bcReader{data: payload}
	entry, err := r.readString()
	if err != nil {
		return nil, fmt.Errorf("tsx: decode entry: %w", err)
	}
	count, err := r.readUvarint()
	if err != nil {
		return nil, fmt.Errorf("tsx: decode module count: %w", err)
	}
	if count == 0 || count > 100_000 {
		return nil, fmt.Errorf("tsx: invalid module count %d", count)
	}

	mods := make(map[string]*Module, count)
	for range count {
		name, err := r.readString()
		if err != nil {
			return nil, fmt.Errorf("tsx: decode module name: %w", err)
		}
		fn, err := r.readFunction()
		if err != nil {
			return nil, fmt.Errorf("tsx: decode module %q: %w", name, err)
		}
		if err := VerifyFunction(fn); err != nil {
			return nil, fmt.Errorf("tsx: verify module %q: %w", name, err)
		}
		hasEarly, err := r.readBool()
		if err != nil {
			return nil, fmt.Errorf("tsx: decode early flag for %q: %w", name, err)
		}
		var early *bytecode.Function
		if hasEarly {
			early, err = r.readFunction()
			if err != nil {
				return nil, fmt.Errorf("tsx: decode early module %q: %w", name, err)
			}
			if err := VerifyFunction(early); err != nil {
				return nil, fmt.Errorf("tsx: verify early module %q: %w", name, err)
			}
		}
		mods[name] = &Module{Code: fn, Early: early}
	}
	if r.pos != len(r.data) {
		return nil, fmt.Errorf("tsx: %d trailing bytes in bytecode bundle", len(r.data)-r.pos)
	}
	return &Bundle{Entry: entry, Modules: mods}, nil
}

// VerifyFunction recomputes overlap-call marks and verifies registers across fn
// and all nested closures.
func VerifyFunction(fn *bytecode.Function) error {
	bytecode.MarkOverlapCalls(fn)
	if err := bytecode.VerifyRegisters(fn); err != nil {
		return err
	}
	for _, ch := range fn.Children {
		if err := VerifyFunction(ch); err != nil {
			return err
		}
	}
	return nil
}

// BuildGlobalExportModule synthesizes a verified *bytecode.Function ES module
// directly in Go (requiring ZERO parser or compiler!) equivalent to:
//
//	const __obj = globalThis[globalName];
//	export const { ...names } = __obj;
//	export default __obj;
func BuildGlobalExportModule(modName, globalName string, names []string) *bytecode.Function {
	seen := make(map[string]bool, len(names)+1)
	all := make([]string, 0, len(names)+1)
	for _, n := range names {
		if n != "" && !seen[n] {
			seen[n] = true
			all = append(all, n)
		}
	}
	if !seen["default"] {
		all = append(all, "default")
	}
	slices.SortFunc(all, strings.Compare)

	exports := make([]bytecode.Export, len(all))
	layout := make(bytecode.CaptureLayout, len(all))
	consts := make([]bytecode.Const, 0, len(all)+1)
	consts = append(consts, makeConstKey(globalName))

	code := make([]uint32, 0, 2+len(all)*4+1)
	var ic uint32

	code = append(code, bytecode.EncodeABC(bytecode.GetGlobal, 0, 0, 0), bytecode.ExtraArg(0, uint16(ic)))
	ic++

	for i, name := range all {
		exports[i] = bytecode.Export{Name: name, Slot: i}
		layout[i] = bytecode.NoRegister

		reg := uint8(0)
		if name != "default" {
			kIdx := uint16(len(consts))
			consts = append(consts, makeConstKey(name))
			code = append(code, bytecode.EncodeABC(bytecode.GetProp, 1, 0, 0), bytecode.ExtraArg(kIdx, uint16(ic)))
			ic++
			reg = 1
		}
		if i < 256 {
			code = append(code, bytecode.EncodeABC(bytecode.SetEnv, reg, 0, uint8(i)))
		} else {
			code = append(code, bytecode.EncodeABC(bytecode.SetEnvW, reg, 0, 0), uint32(i))
		}
	}
	code = append(code, bytecode.EncodeABC(bytecode.RetUndef, 0, 0, 0))

	fn := &bytecode.Function{
		Strict:        true,
		Kind:          bytecode.KindModule,
		NumRegs:       2,
		ICCount:       ic,
		Code:          code,
		Consts:        consts,
		CaptureLayout: layout,
		Source:        &bytecode.SourceInfo{Name: modName},
		Module: &bytecode.Module{
			Exports: exports,
			BodyPC:  0,
		},
	}
	bytecode.MarkOverlapCalls(fn)
	return fn
}

func makeConstKey(s string) bytecode.Const {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	c := bytecode.Const{
		Kind:    bytecode.ConstString,
		Str:     s,
		IsASCII: ascii,
		Key:     true,
	}
	if !ascii {
		c.Units = utf16.Encode([]rune(s))
	}
	return c
}

// --- Binary writer & reader ---

type bcWriter struct {
	buf         *bytes.Buffer
	stripSource bool
	tmp         [binary.MaxVarintLen64]byte
}

func (w *bcWriter) writeByte(b byte) { w.buf.WriteByte(b) }
func (w *bcWriter) writeBool(v bool) {
	if v {
		w.buf.WriteByte(1)
	} else {
		w.buf.WriteByte(0)
	}
}
func (w *bcWriter) writeUvarint(v uint64) {
	n := binary.PutUvarint(w.tmp[:], v)
	w.buf.Write(w.tmp[:n])
}
func (w *bcWriter) writeVarint(v int64) {
	n := binary.PutVarint(w.tmp[:], v)
	w.buf.Write(w.tmp[:n])
}
func (w *bcWriter) writeUint32(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	w.buf.Write(b[:])
}
func (w *bcWriter) writeUint64(v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	w.buf.Write(b[:])
}
func (w *bcWriter) writeString(s string) {
	w.writeUvarint(uint64(len(s)))
	w.buf.WriteString(s)
}
func (w *bcWriter) writeStringSlice(ss []string) {
	w.writeUvarint(uint64(len(ss)))
	for _, s := range ss {
		w.writeString(s)
	}
}

func (w *bcWriter) writeFunction(fn *bytecode.Function) {
	w.writeString(fn.Name)
	w.writeVarint(int64(fn.Length))
	w.writeByte(byte(fn.Kind))
	var flags uint16
	if fn.Strict {
		flags |= 1 << 0
	}
	if fn.HasRest {
		flags |= 1 << 1
	}
	if fn.HasArguments {
		flags |= 1 << 2
	}
	if fn.ForwardArguments {
		flags |= 1 << 3
	}
	if fn.NewTarget {
		flags |= 1 << 4
	}
	if fn.Generator {
		flags |= 1 << 5
	}
	if fn.Async {
		flags |= 1 << 6
	}
	if fn.ScriptOrModule {
		flags |= 1 << 7
	}
	w.writeUvarint(uint64(flags))
	w.writeUvarint(uint64(fn.NumRegs))
	w.writeUvarint(uint64(fn.NumParams))
	w.writeUvarint(uint64(fn.ICCount))

	w.writeUvarint(uint64(len(fn.Code)))
	for _, instr := range fn.Code {
		w.writeUint32(instr)
	}
	w.writeUvarint(uint64(len(fn.Consts)))
	for _, c := range fn.Consts {
		w.writeConst(c)
	}
	w.writeUvarint(uint64(len(fn.Handlers)))
	for _, h := range fn.Handlers {
		w.writeUvarint(uint64(h.Start))
		w.writeUvarint(uint64(h.End))
		w.writeUvarint(uint64(h.Handler))
		w.writeUvarint(uint64(h.StackDepth))
		w.writeByte(byte(h.Kind))
		w.writeUvarint(uint64(h.Reg))
	}
	w.writeUvarint(uint64(len(fn.CaptureLayout)))
	for _, slot := range fn.CaptureLayout {
		w.writeUvarint(uint64(slot))
	}
	w.writeUvarint(uint64(len(fn.LineTable)))
	var prevPC uint32
	var prevLine int32
	for _, le := range fn.LineTable {
		w.writeUvarint(uint64(le.PC - prevPC))
		w.writeVarint(int64(le.Line - prevLine))
		w.writeVarint(int64(le.Col))
		prevPC = le.PC
		prevLine = le.Line
	}
	w.writeBool(fn.Source != nil)
	if fn.Source != nil {
		w.writeString(fn.Source.Name)
		if w.stripSource {
			w.writeString("")
			w.writeVarint(0)
			w.writeVarint(0)
		} else {
			w.writeString(fn.Source.Src)
			w.writeVarint(int64(fn.Source.Start))
			w.writeVarint(int64(fn.Source.End))
		}
	}
	w.writeBool(fn.Module != nil)
	if fn.Module != nil {
		m := fn.Module
		w.writeVarint(int64(m.BodyPC))
		w.writeUvarint(uint64(len(m.Exports)))
		for _, e := range m.Exports {
			w.writeString(e.Name)
			w.writeVarint(int64(e.Slot))
		}
		w.writeBool(m.Links != nil)
		if m.Links != nil {
			l := m.Links
			w.writeUvarint(uint64(len(l.Requests)))
			for _, req := range l.Requests {
				w.writeString(req.Specifier)
				w.writeVarint(int64(req.Line))
				w.writeVarint(int64(req.Col))
			}
			w.writeUvarint(uint64(len(l.Imports)))
			for _, imp := range l.Imports {
				w.writeVarint(int64(imp.Request))
				w.writeString(imp.Name)
				w.writeBool(imp.Namespace)
				w.writeVarint(int64(imp.Slot))
				w.writeVarint(int64(imp.Line))
				w.writeVarint(int64(imp.Col))
			}
			w.writeUvarint(uint64(len(l.Reexports)))
			for _, re := range l.Reexports {
				w.writeString(re.Name)
				w.writeVarint(int64(re.Request))
				w.writeString(re.Import)
				w.writeBool(re.All)
				w.writeVarint(int64(re.Line))
				w.writeVarint(int64(re.Col))
			}
			w.writeUvarint(uint64(len(l.Stars)))
			for _, st := range l.Stars {
				w.writeVarint(int64(st.Request))
				w.writeVarint(int64(st.Line))
				w.writeVarint(int64(st.Col))
			}
		}
	}
	w.writeBool(fn.Extra != nil)
	if fn.Extra != nil {
		ex := fn.Extra
		w.writeBool(ex.Globals != nil)
		if ex.Globals != nil {
			w.writeStringSlice(ex.Globals.Lexical)
			w.writeStringSlice(ex.Globals.Function)
			w.writeStringSlice(ex.Globals.Var)
			w.writeStringSlice(ex.Globals.AnnexB)
			w.writeBool(ex.Globals.Eval)
		}
		w.writeUvarint(uint64(len(ex.Evals)))
		for _, es := range ex.Evals {
			w.writeEvalScope(es)
		}
	}
	w.writeUvarint(uint64(len(fn.Children)))
	for _, ch := range fn.Children {
		w.writeFunction(ch)
	}
}

func (w *bcWriter) writeConst(c bytecode.Const) {
	w.writeByte(byte(c.Kind))
	switch c.Kind {
	case bytecode.ConstNumber:
		w.writeUint64(math.Float64bits(c.Num))
	case bytecode.ConstString:
		w.writeString(c.Str)
		var b uint8
		if c.IsASCII {
			b |= 1
		}
		if c.Key {
			b |= 2
		}
		w.writeByte(b)
		if !c.IsASCII {
			w.writeUvarint(uint64(len(c.Units)))
			for _, u := range c.Units {
				w.writeUvarint(uint64(u))
			}
		}
	case bytecode.ConstBigInt:
		w.writeString(c.Str)
	case bytecode.ConstRegExp:
		w.writeString(c.Str)
		w.writeString(c.Flags)
	case bytecode.ConstTemplate:
		w.writeStringSlice(c.Cooked)
		w.writeStringSlice(c.Raw)
	case bytecode.ConstFunction:
		w.writeVarint(int64(c.Index))
	case bytecode.ConstNull, bytecode.ConstUndefined:
	}
}

func (w *bcWriter) writeEvalScope(es *bytecode.EvalScope) {
	w.writeBool(es != nil)
	if es == nil {
		return
	}
	w.writeVarint(int64(es.Var))
	w.writeVarint(int64(es.This))
	w.writeVarint(int64(es.Fields))
	w.writeByte(es.FuncKind)
	var f uint8
	if es.Derived {
		f |= 1
	}
	if es.Strict {
		f |= 2
	}
	if es.InParams {
		f |= 4
	}
	if es.Module {
		f |= 8
	}
	w.writeByte(f)
	w.writeEvalLevel(es.Env)
}

func (w *bcWriter) writeEvalLevel(l *bytecode.EvalLevel) {
	w.writeBool(l != nil)
	if l == nil {
		return
	}
	w.writeByte(l.Kind)
	w.writeStringSlice(l.Names)
	w.writeUvarint(uint64(len(l.Kinds)))
	w.buf.Write(l.Kinds)
	w.writeUvarint(uint64(len(l.TDZ)))
	for _, t := range l.TDZ {
		w.writeBool(t)
	}
	w.writeEvalLevel(l.Outer)
}

type bcReader struct {
	data []byte
	pos  int
}

func (r *bcReader) readByte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	b := r.data[r.pos]
	r.pos++
	return b, nil
}
func (r *bcReader) readBool() (bool, error) {
	b, err := r.readByte()
	return b != 0, err
}
func (r *bcReader) readUvarint() (uint64, error) {
	v, n := binary.Uvarint(r.data[r.pos:])
	if n <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	r.pos += n
	return v, nil
}
func (r *bcReader) readVarint() (int64, error) {
	v, n := binary.Varint(r.data[r.pos:])
	if n <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	r.pos += n
	return v, nil
}
func (r *bcReader) readUint32() (uint32, error) {
	if r.pos+4 > len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	v := binary.LittleEndian.Uint32(r.data[r.pos : r.pos+4])
	r.pos += 4
	return v, nil
}
func (r *bcReader) readUint64() (uint64, error) {
	if r.pos+8 > len(r.data) {
		return 0, io.ErrUnexpectedEOF
	}
	v := binary.LittleEndian.Uint64(r.data[r.pos : r.pos+8])
	r.pos += 8
	return v, nil
}
func (r *bcReader) readString() (string, error) {
	n, err := r.readUvarint()
	if err != nil {
		return "", err
	}
	if n > uint64(len(r.data)-r.pos) {
		return "", io.ErrUnexpectedEOF
	}
	s := string(r.data[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return s, nil
}
func (r *bcReader) readStringSlice() ([]string, error) {
	n, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	if n > uint64(len(r.data)-r.pos) {
		return nil, io.ErrUnexpectedEOF
	}
	out := make([]string, n)
	for i := range n {
		s, err := r.readString()
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

func (r *bcReader) readFunction() (*bytecode.Function, error) {
	fn := &bytecode.Function{}
	var err error
	if fn.Name, err = r.readString(); err != nil {
		return nil, err
	}
	length, err := r.readVarint()
	if err != nil {
		return nil, err
	}
	fn.Length = int(length)
	kind, err := r.readByte()
	if err != nil {
		return nil, err
	}
	fn.Kind = bytecode.Kind(kind)
	flags, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	fn.Strict = flags&(1<<0) != 0
	fn.HasRest = flags&(1<<1) != 0
	fn.HasArguments = flags&(1<<2) != 0
	fn.ForwardArguments = flags&(1<<3) != 0
	fn.NewTarget = flags&(1<<4) != 0
	fn.Generator = flags&(1<<5) != 0
	fn.Async = flags&(1<<6) != 0
	fn.ScriptOrModule = flags&(1<<7) != 0

	numRegs, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	fn.NumRegs = uint16(numRegs)
	numParams, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	fn.NumParams = uint16(numParams)
	icCount, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	fn.ICCount = uint32(icCount)

	codeLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if codeLen > uint64(len(r.data)-r.pos)/4 {
		return nil, io.ErrUnexpectedEOF
	}
	if codeLen > 0 {
		fn.Code = make([]uint32, codeLen)
		for i := range codeLen {
			fn.Code[i], err = r.readUint32()
			if err != nil {
				return nil, err
			}
		}
	}
	constLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if constLen > uint64(len(r.data)-r.pos) {
		return nil, io.ErrUnexpectedEOF
	}
	if constLen > 0 {
		fn.Consts = make([]bytecode.Const, constLen)
		for i := range constLen {
			fn.Consts[i], err = r.readConst()
			if err != nil {
				return nil, err
			}
		}
	}
	hLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if hLen > uint64(len(r.data)-r.pos) {
		return nil, io.ErrUnexpectedEOF
	}
	if hLen > 0 {
		fn.Handlers = make([]bytecode.Handler, hLen)
		for i := range hLen {
			st, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			en, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			hp, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			sd, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			hk, err := r.readByte()
			if err != nil {
				return nil, err
			}
			reg, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			fn.Handlers[i] = bytecode.Handler{
				Start: uint32(st), End: uint32(en), Handler: uint32(hp),
				StackDepth: uint16(sd), Kind: bytecode.HandlerKind(hk), Reg: uint16(reg),
			}
		}
	}
	capLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if capLen > uint64(len(r.data)-r.pos) {
		return nil, io.ErrUnexpectedEOF
	}
	if capLen > 0 {
		fn.CaptureLayout = make(bytecode.CaptureLayout, capLen)
		for i := range capLen {
			slot, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			fn.CaptureLayout[i] = uint16(slot)
		}
	}
	ltLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if ltLen > uint64(len(r.data)-r.pos) {
		return nil, io.ErrUnexpectedEOF
	}
	if ltLen > 0 {
		fn.LineTable = make([]bytecode.LineEntry, ltLen)
		var pc uint32
		var line int32
		for i := range ltLen {
			dpc, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			dline, err := r.readVarint()
			if err != nil {
				return nil, err
			}
			col, err := r.readVarint()
			if err != nil {
				return nil, err
			}
			pc += uint32(dpc)
			line += int32(dline)
			fn.LineTable[i] = bytecode.LineEntry{PC: pc, Line: line, Col: int32(col)}
		}
	}
	hasSrc, err := r.readBool()
	if err != nil {
		return nil, err
	}
	if hasSrc {
		name, err := r.readString()
		if err != nil {
			return nil, err
		}
		src, err := r.readString()
		if err != nil {
			return nil, err
		}
		start, err := r.readVarint()
		if err != nil {
			return nil, err
		}
		end, err := r.readVarint()
		if err != nil {
			return nil, err
		}
		fn.Source = &bytecode.SourceInfo{Name: name, Src: src, Start: int(start), End: int(end)}
	}
	hasMod, err := r.readBool()
	if err != nil {
		return nil, err
	}
	if hasMod {
		m := &bytecode.Module{}
		bodyPC, err := r.readVarint()
		if err != nil {
			return nil, err
		}
		m.BodyPC = int(bodyPC)
		expLen, err := r.readUvarint()
		if err != nil {
			return nil, err
		}
		if expLen > 0 {
			m.Exports = make([]bytecode.Export, expLen)
			for i := range expLen {
				en, err := r.readString()
				if err != nil {
					return nil, err
				}
				es, err := r.readVarint()
				if err != nil {
					return nil, err
				}
				m.Exports[i] = bytecode.Export{Name: en, Slot: int(es)}
			}
		}
		hasLinks, err := r.readBool()
		if err != nil {
			return nil, err
		}
		if hasLinks {
			l := &bytecode.Links{}
			reqLen, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			if reqLen > 0 {
				l.Requests = make([]bytecode.Request, reqLen)
				for i := range reqLen {
					sp, err := r.readString()
					if err != nil {
						return nil, err
					}
					ln, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					cl, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					l.Requests[i] = bytecode.Request{Specifier: sp, Line: int32(ln), Col: int32(cl)}
				}
			}
			impLen, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			if impLen > 0 {
				l.Imports = make([]bytecode.Import, impLen)
				for i := range impLen {
					rq, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					nm, err := r.readString()
					if err != nil {
						return nil, err
					}
					ns, err := r.readBool()
					if err != nil {
						return nil, err
					}
					sl, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					ln, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					cl, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					l.Imports[i] = bytecode.Import{Request: int(rq), Name: nm, Namespace: ns, Slot: int(sl), Line: int32(ln), Col: int32(cl)}
				}
			}
			reLen, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			if reLen > 0 {
				l.Reexports = make([]bytecode.Reexport, reLen)
				for i := range reLen {
					nm, err := r.readString()
					if err != nil {
						return nil, err
					}
					rq, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					im, err := r.readString()
					if err != nil {
						return nil, err
					}
					all, err := r.readBool()
					if err != nil {
						return nil, err
					}
					ln, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					cl, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					l.Reexports[i] = bytecode.Reexport{Name: nm, Request: int(rq), Import: im, All: all, Line: int32(ln), Col: int32(cl)}
				}
			}
			stLen, err := r.readUvarint()
			if err != nil {
				return nil, err
			}
			if stLen > 0 {
				l.Stars = make([]bytecode.Star, stLen)
				for i := range stLen {
					rq, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					ln, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					cl, err := r.readVarint()
					if err != nil {
						return nil, err
					}
					l.Stars[i] = bytecode.Star{Request: int(rq), Line: int32(ln), Col: int32(cl)}
				}
			}
			m.Links = l
		}
		fn.Module = m
	}
	hasExtra, err := r.readBool()
	if err != nil {
		return nil, err
	}
	if hasExtra {
		ex := &bytecode.Extra{}
		hasGlobals, err := r.readBool()
		if err != nil {
			return nil, err
		}
		if hasGlobals {
			g := &bytecode.GlobalNames{}
			if g.Lexical, err = r.readStringSlice(); err != nil {
				return nil, err
			}
			if g.Function, err = r.readStringSlice(); err != nil {
				return nil, err
			}
			if g.Var, err = r.readStringSlice(); err != nil {
				return nil, err
			}
			if g.AnnexB, err = r.readStringSlice(); err != nil {
				return nil, err
			}
			if g.Eval, err = r.readBool(); err != nil {
				return nil, err
			}
			ex.Globals = g
		}
		evLen, err := r.readUvarint()
		if err != nil {
			return nil, err
		}
		if evLen > 0 {
			ex.Evals = make([]*bytecode.EvalScope, evLen)
			for i := range evLen {
				if ex.Evals[i], err = r.readEvalScope(); err != nil {
					return nil, err
				}
			}
		}
		fn.Extra = ex
	}
	chLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if chLen > uint64(len(r.data)-r.pos) {
		return nil, io.ErrUnexpectedEOF
	}
	if chLen > 0 {
		fn.Children = make([]*bytecode.Function, chLen)
		for i := range chLen {
			fn.Children[i], err = r.readFunction()
			if err != nil {
				return nil, err
			}
		}
	}
	return fn, nil
}

func (r *bcReader) readConst() (bytecode.Const, error) {
	k, err := r.readByte()
	if err != nil {
		return bytecode.Const{}, err
	}
	c := bytecode.Const{Kind: bytecode.ConstKind(k)}
	switch c.Kind {
	case bytecode.ConstNumber:
		bits, err := r.readUint64()
		if err != nil {
			return c, err
		}
		c.Num = math.Float64frombits(bits)
	case bytecode.ConstString:
		if c.Str, err = r.readString(); err != nil {
			return c, err
		}
		flags, err := r.readByte()
		if err != nil {
			return c, err
		}
		c.IsASCII = flags&1 != 0
		c.Key = flags&2 != 0
		if !c.IsASCII {
			uLen, err := r.readUvarint()
			if err != nil {
				return c, err
			}
			if uLen > 0 {
				c.Units = make([]uint16, uLen)
				for i := range uLen {
					u, err := r.readUvarint()
					if err != nil {
						return c, err
					}
					c.Units[i] = uint16(u)
				}
			}
		}
	case bytecode.ConstBigInt:
		if c.Str, err = r.readString(); err != nil {
			return c, err
		}
	case bytecode.ConstRegExp:
		if c.Str, err = r.readString(); err != nil {
			return c, err
		}
		if c.Flags, err = r.readString(); err != nil {
			return c, err
		}
	case bytecode.ConstTemplate:
		if c.Cooked, err = r.readStringSlice(); err != nil {
			return c, err
		}
		if c.Raw, err = r.readStringSlice(); err != nil {
			return c, err
		}
	case bytecode.ConstFunction:
		idx, err := r.readVarint()
		if err != nil {
			return c, err
		}
		c.Index = int(idx)
	case bytecode.ConstNull, bytecode.ConstUndefined:
	default:
		return c, fmt.Errorf("unknown const kind %d", c.Kind)
	}
	return c, nil
}

func (r *bcReader) readEvalScope() (*bytecode.EvalScope, error) {
	ok, err := r.readBool()
	if err != nil || !ok {
		return nil, err
	}
	v, err := r.readVarint()
	if err != nil {
		return nil, err
	}
	th, err := r.readVarint()
	if err != nil {
		return nil, err
	}
	fi, err := r.readVarint()
	if err != nil {
		return nil, err
	}
	fk, err := r.readByte()
	if err != nil {
		return nil, err
	}
	fl, err := r.readByte()
	if err != nil {
		return nil, err
	}
	env, err := r.readEvalLevel()
	if err != nil {
		return nil, err
	}
	return &bytecode.EvalScope{
		Env: env, Var: int(v), This: int(th), Fields: int(fi), FuncKind: fk,
		Derived: fl&1 != 0, Strict: fl&2 != 0, InParams: fl&4 != 0, Module: fl&8 != 0,
	}, nil
}

func (r *bcReader) readEvalLevel() (*bytecode.EvalLevel, error) {
	ok, err := r.readBool()
	if err != nil || !ok {
		return nil, err
	}
	kind, err := r.readByte()
	if err != nil {
		return nil, err
	}
	names, err := r.readStringSlice()
	if err != nil {
		return nil, err
	}
	kLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	if kLen > uint64(len(r.data)-r.pos) {
		return nil, io.ErrUnexpectedEOF
	}
	var kinds []uint8
	if kLen > 0 {
		kinds = make([]uint8, kLen)
		copy(kinds, r.data[r.pos:r.pos+int(kLen)])
		r.pos += int(kLen)
	}
	tLen, err := r.readUvarint()
	if err != nil {
		return nil, err
	}
	var tdz []bool
	if tLen > 0 {
		tdz = make([]bool, tLen)
		for i := range tLen {
			if tdz[i], err = r.readBool(); err != nil {
				return nil, err
			}
		}
	}
	outer, err := r.readEvalLevel()
	if err != nil {
		return nil, err
	}
	return &bytecode.EvalLevel{Kind: kind, Names: names, Kinds: kinds, TDZ: tdz, Outer: outer}, nil
}
