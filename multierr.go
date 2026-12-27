package ttlcache

import (
	"errors"
	"math"
	"sync/atomic"
)

type multierr struct {
	lim uint64
	buf []error

	c, off atomic.Uint64
}

var ErrTooMany = errors.New("too many errors")

func newMultierr(limit uint64) *multierr {
	c := &multierr{
		lim: limit,
		buf: make([]error, limit+1),
	}
	c.c.Store(math.MaxUint64)
	return c
}

func (c *multierr) add(err error) {
	if pos := c.c.Add(1); pos < c.lim {
		c.buf[pos] = err
		c.off.Add(1)
		return
	}
}

func (c *multierr) join() error {
	n := c.off.Load()
	switch {
	case n > 1:
		if n == c.lim {
			c.buf[n] = ErrTooMany
		}
		return errors.Join(c.buf...)
	case n == 1:
		return c.buf[0]
	default:
		return nil
	}
}
