package agent

import (
	"bytes"
	"io"
)

// backwardChunk is how much ScanLinesBackward reads at a time.
const backwardChunk = 64 << 10

// ScanLinesBackward calls fn with each line of the first size bytes of r,
// last line first, without the line's "\n" (or "\r\n"). It stops when fn
// returns false; fn must not keep the line after it returns. Reading from
// the end keeps finding the latest entry of a large transcript fast. Empty
// lines are skipped.
func ScanLinesBackward(r io.ReaderAt, size int64, fn func(line []byte) bool) error {
	return scanLinesBackward(r, size, backwardChunk, fn)
}

func scanLinesBackward(r io.ReaderAt, size int64, chunk int64, fn func([]byte) bool) error {
	// tail is the end of a line whose start is further back, in file order:
	// one piece per chunk read, so a long line is copied once, not once per
	// chunk.
	var tail [][]byte
	end := size
	for end > 0 {
		start := max(end-chunk, 0)
		buf := make([]byte, end-start)
		if _, err := r.ReadAt(buf, start); err != nil && err != io.EOF {
			return err
		}
		for {
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 {
				break
			}
			line := buf[i+1:]
			if len(tail) > 0 {
				line = bytes.Join(append([][]byte{line}, tail...), nil)
				tail = nil
			}
			if !emit(line, fn) {
				return nil
			}
			buf = buf[:i]
		}
		if len(buf) > 0 {
			tail = append([][]byte{buf}, tail...)
		}
		end = start
	}
	emit(bytes.Join(tail, nil), fn)
	return nil
}

// emit passes a non-empty line to fn, and reports whether to go on.
func emit(line []byte, fn func([]byte) bool) bool {
	line = bytes.TrimSuffix(line, []byte("\r"))
	if len(line) == 0 {
		return true
	}
	return fn(line)
}
