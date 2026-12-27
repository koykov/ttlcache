package endec

import (
	"bytes"
	"encoding/gob"
)

type GOB[T any] struct{}

func (t GOB[T]) Encode(dst []byte, v T) ([]byte, int, error) {
	off := len(dst)
	buf := bytes.NewBuffer(dst)
	if err := gob.NewEncoder(buf).Encode(v); err != nil {
		return dst, len(dst) - off, err
	}
	dst = buf.Bytes()
	return dst, len(dst) - off, nil
}

func (t GOB[T]) Decode(v *T, p []byte) error {
	return gob.NewDecoder(bytes.NewReader(p)).Decode(v)
}
