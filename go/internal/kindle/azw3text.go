package kindle

import (
	"encoding/binary"
	"fmt"
	"os"
)

// AZW3Text returns the uncompressed KF8 text stream of an AZW3. Kindle reader
// positions are byte offsets into this stream. Only uncompressed (PalmDOC
// compression=1) files are accepted; the bundled writer emits that form.
func AZW3Text(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < 86 {
		return nil, fmt.Errorf("AZW3 文件过小: %s", path)
	}
	count := int(binary.BigEndian.Uint16(data[76:78]))
	if count < 2 || 78+count*8 > len(data) {
		return nil, fmt.Errorf("AZW3 记录表损坏: %s", path)
	}
	offset := func(i int) int {
		if i >= count {
			return len(data)
		}
		return int(binary.BigEndian.Uint32(data[78+i*8 : 82+i*8]))
	}
	record0Start, record0End := offset(0), offset(1)
	// The record table is attacker/corruption controlled: validate both
	// offsets before slicing (a truncated file used to panic here).
	if record0Start < 0 || record0End < record0Start || record0End > len(data) {
		return nil, fmt.Errorf("AZW3 记录表越界: %s", path)
	}
	record0 := data[record0Start:record0End]
	if len(record0) < 16 {
		return nil, fmt.Errorf("AZW3 头记录损坏: %s", path)
	}
	if compression := binary.BigEndian.Uint16(record0[0:2]); compression != 1 {
		return nil, fmt.Errorf("AZW3 使用压缩文本（%d），暂不支持位置映射", compression)
	}
	textRecords := int(binary.BigEndian.Uint16(record0[8:10]))
	textLength := int(binary.BigEndian.Uint32(record0[4:8]))
	if textRecords <= 0 || 1+textRecords > count {
		return nil, fmt.Errorf("AZW3 文本记录数无效: %s", path)
	}
	// Never trust the 32-bit length for the allocation; a corrupt value must
	// not trigger a multi-gigabyte make().
	capacity := textLength
	if capacity < 0 || capacity > len(data) {
		capacity = len(data)
	}
	text := make([]byte, 0, capacity)
	for i := 1; i <= textRecords; i++ {
		start, end := offset(i), offset(i+1)
		if start < 0 || end < start || end > len(data) {
			return nil, fmt.Errorf("AZW3 文本记录越界: %s", path)
		}
		text = append(text, data[start:end]...)
	}
	if textLength > 0 && len(text) > textLength {
		text = text[:textLength]
	}
	return text, nil
}
