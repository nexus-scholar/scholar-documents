//go:build windows

package documents

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

const (
	ppDigest  = "33688dbee1c23e34b81777e97cb428eb40f24b242c02b5f623484959e830aec8"
	ortDigest = "dfffcbfc0ac2942efeb9fce8205d0f9af25f51397f72a66e7d2578d9af699442"
)

// Keep the checked DLL open without write/delete sharing until unload. Load
// only from a trusted local directory. Resolve imports from System32.
func checkedRuntime(path string) (*os.File, error) {
	if runtime.GOARCH != "amd64" || !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return nil, errors.New("require absolute Windows x64 ONNX Runtime path")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, errors.New("cannot open ONNX Runtime DLL")
	}
	f := os.NewFile(uintptr(h), path)
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, 18446136+1))
	if err != nil || n != 18446136 || fmt.Sprintf("%x", hash.Sum(nil)) != ortDigest {
		f.Close()
		return nil, errors.New("ONNX Runtime DLL digest mismatch")
	}
	return f, nil
}

func checkedModel(path string) ([]byte, error) {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return nil, errors.New("require absolute PP-DocLayout-S model path")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open PP-DocLayout-S model")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4917852+1))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != ppDigest {
		return nil, errors.New("PP-DocLayout-S digest mismatch")
	}
	return b, nil
}

// Small subset of the append-only OrtApi C table. Slot numbers are zero
// based in microsoft/onnxruntime v1.20.0 onnxruntime_c_api.h (API 20).
// Handles are opaque. Output tensor data belongs to its OrtValue.
type ortAPI struct {
	createEnv        func(int32, string, *uintptr) uintptr
	disableTelemetry func(uintptr) uintptr
	options          func(*uintptr) uintptr
	threads          func(uintptr, int32) uintptr
	createSession    func(uintptr, *byte, uintptr, uintptr, *uintptr) uintptr
	allocator        func(*uintptr) uintptr
	tensor           func(uintptr, *int64, uintptr, int32, *uintptr) uintptr
	data             func(uintptr, *unsafe.Pointer) uintptr
	run              func(uintptr, uintptr, **byte, *uintptr, uintptr, **byte, uintptr, *uintptr) uintptr
	shape            func(uintptr, *uintptr) uintptr
	elementType      func(uintptr, *int32) uintptr
	rank             func(uintptr, *uintptr) uintptr
	dims             func(uintptr, *int64, uintptr) uintptr

	releaseEnv, releaseStatus, releaseSession  func(uintptr)
	releaseValue, releaseShape, releaseOptions func(uintptr)
}

func (a *ortAPI) bind(h windows.Handle) error {
	proc, err := windows.GetProcAddress(h, "OrtGetApiBase")
	if err != nil {
		return errors.New("missing ONNX Runtime entry point")
	}
	var base func() *uintptr
	purego.RegisterFunc(&base, proc)
	var getAPI func(uint32) *[101]uintptr
	purego.RegisterFunc(&getAPI, *base())
	table := getAPI(20)
	if table == nil {
		return errors.New("incompatible ONNX Runtime API")
	}
	for slot, fn := range map[int]any{
		3: &a.createEnv, 6: &a.disableTelemetry, 8: &a.createSession, 9: &a.run,
		10: &a.options, 24: &a.threads, 48: &a.tensor, 51: &a.data,
		60: &a.elementType, 61: &a.rank, 62: &a.dims, 65: &a.shape, 78: &a.allocator,
		92: &a.releaseEnv, 93: &a.releaseStatus, 95: &a.releaseSession, 96: &a.releaseValue,
		99: &a.releaseShape, 100: &a.releaseOptions,
	} {
		if table[slot] == 0 {
			return errors.New("missing ONNX Runtime function")
		}
		purego.RegisterFunc(fn, table[slot])
	}
	return nil
}

type ortSession struct {
	ortAPI
	file                *os.File
	dll                 windows.Handle
	env, session, alloc uintptr
}

func (s *ortSession) close() {
	if s.session != 0 {
		s.releaseSession(s.session)
	}
	if s.env != 0 {
		s.releaseEnv(s.env)
	}
	if s.dll != 0 {
		windows.FreeLibrary(s.dll)
	}
	s.file.Close()
}

func (s *ortSession) check(status uintptr, operation string) error {
	if status == 0 {
		return nil
	}
	s.releaseStatus(status)
	return errors.New("ONNX Runtime failed to " + operation)
}

func openORT(opts RegionOptions) (*ortSession, error) {
	weights, err := checkedModel(opts.Model)
	if err != nil {
		return nil, err
	}
	f, err := checkedRuntime(opts.Runtime)
	if err != nil {
		return nil, err
	}
	s := &ortSession{file: f}
	if err = s.start(weights); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *ortSession) start(weights []byte) error {
	var err error
	s.dll, err = windows.LoadLibraryEx(s.file.Name(), 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return errors.New("cannot load ONNX Runtime or its system dependencies")
	}
	path := make([]uint16, 32768)
	n, err := windows.GetModuleFileName(s.dll, &path[0], uint32(len(path)))
	if err != nil || int(n) >= len(path) {
		return errors.New("unknown ONNX Runtime path")
	}
	loaded, err := os.Stat(windows.UTF16ToString(path[:n]))
	expected, e := s.file.Stat()
	if err != nil || e != nil || !os.SameFile(loaded, expected) {
		return errors.New("unexpected ONNX Runtime path")
	}
	if err = s.bind(s.dll); err != nil {
		return err
	}
	if err = s.check(s.createEnv(3, "documents", &s.env), "create environment"); err != nil {
		return err
	}
	if err = s.check(s.disableTelemetry(s.env), "disable telemetry"); err != nil {
		return err
	}
	var options uintptr
	if err = s.check(s.options(&options), "create session options"); err != nil {
		return err
	}
	defer s.releaseOptions(options)
	if err = s.check(s.threads(options, 4), "limit CPU threads"); err != nil {
		return err
	}
	if err = s.check(s.allocator(&s.alloc), "get CPU allocator"); err != nil {
		return err
	}
	return s.check(s.createSession(s.env, &weights[0], uintptr(len(weights)), options, &s.session), "load model")
}

const (
	ortFloat = 1
	ortInt32 = 6
)

func (s *ortSession) buffer(value uintptr) (unsafe.Pointer, error) {
	var p unsafe.Pointer
	if err := s.check(s.data(value, &p), "access tensor"); err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("missing tensor data")
	}
	return p, nil
}

func (s *ortSession) output(value uintptr, kind int32, rank int) ([]int64, error) {
	var info, n uintptr
	var typ int32
	if value == 0 {
		return nil, errors.New("missing model output")
	}
	if err := s.check(s.shape(value, &info), "read tensor shape"); err != nil {
		return nil, err
	}
	defer s.releaseShape(info)
	if err := s.check(s.elementType(info, &typ), "read tensor type"); err != nil {
		return nil, err
	}
	if err := s.check(s.rank(info, &n), "read tensor rank"); err != nil {
		return nil, err
	}
	if typ != kind || n != uintptr(rank) {
		return nil, errors.New("unexpected output type or rank")
	}
	dims := make([]int64, rank)
	return dims, s.check(s.dims(info, &dims[0], n), "read tensor dimensions")
}

func (s *ortSession) predict(rgb, scale []float32) ([][6]float32, error) {
	var inputs, outputs [2]uintptr
	defer func() {
		for _, v := range []*[2]uintptr{&inputs, &outputs} {
			for _, h := range v {
				if h != 0 {
					s.releaseValue(h)
				}
			}
		}
	}()
	if len(rgb) != 3*ppSize*ppSize || len(scale) != 2 {
		return nil, errors.New("invalid model input")
	}
	for i, shape := range [][]int64{{1, 3, ppSize, ppSize}, {1, 2}} {
		if err := s.check(s.tensor(s.alloc, &shape[0], uintptr(len(shape)), ortFloat, &inputs[i]), "allocate input"); err != nil {
			return nil, err
		}
		ptr, err := s.buffer(inputs[i])
		if err != nil {
			return nil, err
		}
		src := rgb
		if i == 1 {
			src = scale
		}
		copy(unsafe.Slice((*float32)(ptr), len(src)), src)
	}
	// Input and output names are fixed by the checked export.
	in := [2]*byte{&[]byte("image\x00")[0], &[]byte("scale_factor\x00")[0]}
	out := [2]*byte{&[]byte("fetch_name_0\x00")[0], &[]byte("fetch_name_1\x00")[0]}
	if err := s.check(s.run(s.session, 0, &in[0], &inputs[0], 2, &out[0], 2, &outputs[0]), "run detector"); err != nil {
		return nil, err
	}
	dims, err := s.output(outputs[0], ortFloat, 2)
	if err != nil {
		return nil, err
	}
	count, err := s.output(outputs[1], ortInt32, 1)
	if err != nil {
		return nil, err
	}
	if dims[0] < 0 || dims[0] > 1000 || dims[1] != 6 || count[0] != 1 {
		return nil, errors.New("invalid detection shape")
	}
	p, err := s.buffer(outputs[1])
	if err != nil {
		return nil, err
	}
	n := int(*(*int32)(p))
	if n < 0 || int64(n) > dims[0] {
		return nil, errors.New("invalid detection count")
	}
	if n == 0 {
		return nil, nil
	}
	p, err = s.buffer(outputs[0])
	if err != nil {
		return nil, err
	}
	return append([][6]float32(nil), unsafe.Slice((*[6]float32)(p), n)...), nil
}
