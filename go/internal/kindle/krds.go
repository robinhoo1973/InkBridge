package kindle

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Kindle reader-data-store (.azw3f/.azw3r) parser. The format is a small
// tagged big-endian tree; only the reading-position fields are needed here.
// See KRDS-format.md (kindle-reading-dashboard) for the byte layout.
var krdsSignature = []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x1A, 0xB1, 0x26}

type krdsObject struct {
	name   string
	values []any
}

func decodeKRDS(data []byte) (any, error) {
	r := bytes.NewReader(data)
	sig := make([]byte, len(krdsSignature))
	if _, err := io.ReadFull(r, sig); err != nil {
		return nil, fmt.Errorf("读取 Kindle 阅读数据失败: %w", err)
	}
	if !bytes.Equal(sig, krdsSignature) {
		return nil, fmt.Errorf("不是 Kindle 阅读数据文件")
	}
	first, err := decodeKRDSValue(r)
	if err != nil {
		return nil, err
	}
	if n, ok := asKRDSInt(first); !ok || n != 1 {
		return nil, fmt.Errorf("Kindle 阅读数据头无效")
	}
	countVal, err := decodeKRDSValue(r)
	if err != nil {
		return nil, err
	}
	count, ok := asKRDSInt(countVal)
	if !ok || count < 0 || count > 100000 {
		return nil, fmt.Errorf("Kindle 阅读数据条目数无效")
	}
	root := map[string]any{}
	for i := int64(0); i < count; i++ {
		v, err := decodeKRDSValue(r)
		if err != nil {
			return nil, err
		}
		if obj, ok := v.(*krdsObject); ok {
			root[obj.name] = obj
		}
	}
	return root, nil
}

func decodeKRDSValue(r *bytes.Reader) (any, error) {
	tag, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	switch int8(tag) {
	case 0:
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		return b != 0, nil
	case 1:
		var v int32
		err := binary.Read(r, binary.BigEndian, &v)
		return v, err
	case 2:
		var v int64
		err := binary.Read(r, binary.BigEndian, &v)
		return v, err
	case 3:
		return readKRDSString(r)
	case 4:
		var v uint64
		if err := binary.Read(r, binary.BigEndian, &v); err != nil {
			return nil, err
		}
		return math.Float64frombits(v), nil
	case 5:
		var v int16
		err := binary.Read(r, binary.BigEndian, &v)
		return v, err
	case 6:
		var v uint32
		if err := binary.Read(r, binary.BigEndian, &v); err != nil {
			return nil, err
		}
		return math.Float32frombits(v), nil
	case 7:
		b, err := r.ReadByte()
		return int8(b), err
	case 9:
		b, err := r.ReadByte()
		return b, err
	case -2:
		name, err := readKRDSString(r)
		if err != nil {
			return nil, err
		}
		obj := &krdsObject{name: name}
		for {
			next, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			if int8(next) == -1 {
				return obj, nil
			}
			if err := r.UnreadByte(); err != nil {
				return nil, err
			}
			value, err := decodeKRDSValue(r)
			if err != nil {
				return nil, err
			}
			obj.values = append(obj.values, value)
		}
	default:
		return nil, fmt.Errorf("未知 Kindle 数据类型 %d", int8(tag))
	}
}

func readKRDSString(r *bytes.Reader) (string, error) {
	flag, err := r.ReadByte()
	if err != nil {
		return "", err
	}
	if flag != 0 {
		return "", nil
	}
	var n uint16
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return "", err
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func asKRDSInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case int16:
		return int64(n), true
	case int8:
		return int64(n), true
	}
	return 0, false
}

func findKRDSObject(v any, name string) *krdsObject {
	switch node := v.(type) {
	case *krdsObject:
		if node.name == name {
			return node
		}
		for _, child := range node.values {
			if found := findKRDSObject(child, name); found != nil {
				return found
			}
		}
	case map[string]any:
		if obj, ok := node[name].(*krdsObject); ok {
			return obj
		}
		for _, child := range node {
			if found := findKRDSObject(child, name); found != nil {
				return found
			}
		}
	}
	return nil
}

func krdsPosition(obj *krdsObject) (int64, bool) {
	if obj == nil || len(obj.values) == 0 {
		return 0, false
	}
	// Old-style lpr stores the position directly; newer records prepend a
	// small version number. fpr always starts with the position string.
	if s, ok := obj.values[0].(string); ok {
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return n, err == nil && n >= 0
	}
	if version, ok := asKRDSInt(obj.values[0]); ok && version <= 2 && len(obj.values) > 1 {
		if s, ok := obj.values[1].(string); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
			return n, err == nil && n >= 0
		}
	}
	return 0, false
}

// ReadKindlePosition returns the last-page-read byte position from a book's
// .sdr sidecar. It falls back to the furthest-position record. KFX positions
// (base64:eid form) are rejected; this path is for AZW3/KF8.
func ReadKindlePosition(bookPath string) (int64, error) {
	ext := filepath.Ext(bookPath)
	sdrDir := strings.TrimSuffix(bookPath, ext) + ".sdr"
	var files []string
	err := filepath.WalkDir(sdrDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".azw3f", ".azw3r":
			files = append(files, path)
		}
		return nil
	})
	if err != nil || len(files) == 0 {
		return 0, fmt.Errorf("Kindle 尚未记录该书的阅读位置")
	}
	// A .sdr can hold both .azw3f and .azw3r. The old code returned the first
	// lpr it saw and kept the last fpr, so an older sidecar could win. Pick
	// the lpr from the newest file; fall back to the furthest fpr.
	var last int64
	var lastMod time.Time
	haveLast := false
	var furthest int64
	var haveFurthest bool
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		root, err := decodeKRDS(data)
		if err != nil {
			continue
		}
		mod := time.Time{}
		if info, statErr := os.Stat(file); statErr == nil {
			mod = info.ModTime()
		}
		if pos, ok := krdsPosition(findKRDSObject(root, "lpr")); ok {
			if !haveLast || mod.After(lastMod) {
				last, lastMod, haveLast = pos, mod, true
			}
		}
		if pos, ok := krdsPosition(findKRDSObject(root, "fpr")); ok && (!haveFurthest || pos > furthest) {
			furthest, haveFurthest = pos, true
		}
	}
	if haveLast {
		return last, nil
	}
	if haveFurthest {
		return furthest, nil
	}
	return 0, fmt.Errorf("Kindle 阅读位置格式不受支持")
}
