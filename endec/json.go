package endec

import "encoding/json"

type JSON[T any] struct{}

func (t JSON[T]) Encode(dst []byte, v T) ([]byte, int, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return dst, 0, err
	}
	dst = append(dst, b...)
	return dst, len(b), nil
}

func (t JSON[T]) Decode(v *T, p []byte) error {
	return json.Unmarshal(p, v)
}
