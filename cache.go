package ttlcache

import (
	"io"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/koykov/bitset"
)

type Cache[T any] interface {
	Set(key string, value T) error
	Get(key string) (T, error)
	Delete(key string) error
	Extract(key string) (T, error)
	Close() error
	Reset() error
}

type cache[T any] struct {
	bitset.Bitset
	status  uint32
	conf    *Config[T]
	buckets []bucket[T]
	null    T
}

func New[T any](conf *Config[T]) (Cache[T], error) {
	if conf == nil {
		return nil, ErrNoConfig
	}
	c := &cache[T]{
		status: cacheStatusActive,
		conf:   conf.Copy(),
	}
	c.null = c.ensureValue(c.null)

	if err := c.init(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *cache[T]) Set(key string, value T) error {
	if err := c.checkCache(cacheStatusActive); err != nil {
		return err
	}
	hkey := c.conf.Hasher.Sum64(key)
	b := &c.buckets[hkey%uint64(c.conf.Buckets)]
	return b.set(hkey, value)
}

func (c *cache[T]) Get(key string) (T, error) {
	if err := c.checkCache(cacheStatusActive); err != nil {
		return c.null, err
	}
	hkey := c.conf.Hasher.Sum64(key)
	b := &c.buckets[hkey%uint64(c.conf.Buckets)]
	return b.get(hkey)
}

func (c *cache[T]) Delete(key string) error {
	if err := c.checkCache(cacheStatusActive); err != nil {
		return err
	}
	hkey := c.conf.Hasher.Sum64(key)
	b := &c.buckets[hkey%uint64(c.conf.Buckets)]
	return b.delete(hkey)
}

func (c *cache[T]) Extract(key string) (T, error) {
	if err := c.checkCache(cacheStatusActive); err != nil {
		return c.null, err
	}
	hkey := c.conf.Hasher.Sum64(key)
	b := &c.buckets[hkey%uint64(c.conf.Buckets)]
	return b.extract(hkey)
}

func (c *cache[T]) Close() error {
	if atomic.LoadUint32(&c.status) == cacheStatusClosed {
		return nil
	}
	if c.CheckBit(flagDumpLoading) {
		return ErrLoading
	}
	atomic.StoreUint32(&c.status, cacheStatusClosed)
	c.conf.Clock.Stop()
	return c.bulkClose()
}

func (c *cache[T]) Reset() error {
	if err := c.checkCache(cacheStatusActive); err != nil {
		return err
	}
	return c.bulkReset()
}

func (c *cache[T]) bulkEvict() error {
	return c.bulkExec(c.conf.EvictWorkers, "eviction", func(b *bucket[T]) error {
		return b.evict()
	})
}

func (c *cache[T]) bulkClose() error {
	return c.bulkExec(c.conf.EvictWorkers, "close", func(b *bucket[T]) error {
		return b.close()
	})
}

func (c *cache[T]) bulkReset() error {
	return c.bulkExec(c.conf.EvictWorkers, "reset", func(b *bucket[T]) error {
		return b.reset()
	})
}

func (c *cache[T]) dump() error {
	if c.conf.DumpWriter == nil {
		return ErrOK
	}
	if err := c.bulkExec(c.conf.DumpWriteWorkers, "dump", func(b *bucket[T]) error { return b.dump() }); err != nil {
		return err
	}
	return c.conf.DumpWriter.Flush()
}

func (c *cache[T]) load() (int, error) {
	defer c.SetBit(flagDumpLoading, false)

	merr := newMultierr(50)
	var lc atomic.Uint64

	stream := make(chan Entry, c.conf.DumpReadBuffer)
	var wg sync.WaitGroup
	for i := uint(0); i < c.conf.DumpReadWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case e, ok := <-stream:
					if !ok {
						return
					}
					bkt := &c.buckets[e.Key%uint64(c.conf.Buckets)]
					var t T
					t = c.ensureValue(t)
					if err := c.conf.DumpDecoder.Decode(&t, e.Body); err != nil {
						merr.add(err)
						continue
					}
					bkt.svcLock()
					if err := bkt.setLF(e.Key, t, int64(e.Expire)); err != nil {
						bkt.svcUnlock()
						merr.add(err)
						continue
					}
					bkt.svcUnlock()
					lc.Add(1)
					c.mw().Load(bkt.id)
				}
			}
		}()
	}

	for {
		e, err := c.conf.DumpReader.Read()
		if err != nil {
			close(stream)
			if err != io.EOF {
				if c.l() != nil {
					c.l().Printf("dump load interrupt due to error: %s", err.Error())
				}
				merr.add(err)
			}
			break
		}
		stream <- e
	}

	wg.Wait()

	return int(lc.Load()), merr.join()
}

func (c *cache[T]) bulkExec(workers uint, op string, fn func(b *bucket[T]) error) error {
	if workers == 0 || workers > c.conf.Buckets {
		workers = c.conf.Buckets
	}

	merr := newMultierr(50)

	bucketQueue := make(chan uint, workers)
	var wg sync.WaitGroup
	for i := uint(0); i < workers; i++ {
		wg.Add(1)
		go func(i uint) {
			defer wg.Done()
			for {
				if idx, ok := <-bucketQueue; ok {
					bkt := &c.buckets[idx]
					if err := fn(bkt); err != nil {
						if c.l() != nil {
							c.l().Printf("bucket #%d: %s failed with error '%s'\n", idx, op, err.Error())
						}
						merr.add(err)
					}
					continue
				}
				break
			}
		}(i)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := uint(0); i < c.conf.Buckets; i++ {
			bucketQueue <- i
		}
		close(bucketQueue)
	}()

	wg.Wait()

	return merr.join()
}

func (c *cache[T]) checkCache(allow uint32) error {
	if status := atomic.LoadUint32(&c.status); status&allow == 0 {
		if status == cacheStatusNil {
			return ErrBadCache
		}
		if status == cacheStatusClosed {
			return ErrCacheClosed
		}
	}
	return nil
}

func (c *cache[T]) mw() MetricsWriter {
	return c.conf.MetricsWriter
}

func (c *cache[T]) l() Logger {
	return c.conf.Logger
}

func (c *cache[T]) init() error {
	if c.conf.Hasher == nil {
		return ErrNoHasher
	}
	if c.conf.Buckets == 0 {
		return ErrNoBuckets
	}
	if c.conf.Size > 0 && c.conf.Size < uint64(c.conf.Buckets) {
		return ErrBadSize
	}
	if c.conf.TTLInterval < 0 {
		return ErrBadTTL
	}
	if c.conf.TTLInterval > 0 && c.conf.TTLInterval < time.Second {
		return ErrShortTTL
	}
	if c.conf.EvictInterval < 0 {
		return ErrBadEvictInterval
	}
	if (c.conf.DumpWriter == nil) != (c.conf.DumpEncoder == nil) {
		return ErrBadDumpConfig
	}
	if (c.conf.DumpReader == nil) != (c.conf.DumpDecoder == nil) {
		return ErrBadDumpConfig
	}

	if c.conf.MetricsWriter == nil {
		c.conf.MetricsWriter = dummyMW{}
	}

	if c.conf.Clock == nil {
		c.conf.Clock = &NativeClock{}
	}
	if !c.conf.Clock.Active() {
		c.conf.Clock.Start()
	}

	var bsize uint64
	if c.conf.Size > 0 {
		bsize = c.conf.Size / uint64(c.conf.Buckets)
	}
	c.buckets = make([]bucket[T], 0, c.conf.Buckets)
	for i := uint(0); i < c.conf.Buckets; i++ {
		c.buckets = append(c.buckets, bucket[T]{
			conf: c.conf,
			id:   strconv.Itoa(int(i)),
			idx:  make(map[uint64]uint, bsize),
			buf:  make([]entry[T], 0, bsize),
			size: bsize,
		})
	}

	if c.conf.TTLInterval > 0 {
		if c.conf.EvictInterval == 0 {
			c.conf.EvictInterval = c.conf.TTLInterval / 2
		}
		if c.conf.EvictWorkers == 0 {
			c.conf.EvictWorkers = defaultEvictWorkers
		}
		c.conf.Clock.Schedule(c.conf.EvictInterval, func() {
			if err := c.bulkEvict(); err != nil && c.l() != nil {
				c.l().Printf("eviction failed with error %s\n", err.Error())
			}
		})
	}

	if c.conf.DumpWriter != nil && c.conf.DumpEncoder != nil && c.conf.DumpInterval > 0 {
		if c.conf.DumpWriteWorkers == 0 {
			c.conf.DumpWriteWorkers = defaultDumpWriteWorkers
		}
		c.conf.Clock.Schedule(c.conf.DumpInterval, func() {
			if err := c.dump(); err != nil && c.l() != nil {
				c.l().Printf("dump write failed with error %s\n", err.Error())
			}
		})
	}

	if c.conf.DumpReader != nil && c.conf.DumpDecoder != nil {
		if c.conf.DumpReadWorkers == 0 {
			c.conf.DumpReadWorkers = defaultDumpReadWorkers
		}
		if c.conf.DumpReadBuffer == 0 {
			c.conf.DumpReadBuffer = c.conf.DumpReadWorkers
		}
		fn := func() {
			lc, err := c.load()
			if c.l() != nil {
				if err != nil {
					c.l().Printf("dump read failed with error %s\n", err.Error())
				} else {
					c.l().Printf("read %d entries from dump\n", lc)
				}
			}
		}
		c.SetBit(flagDumpLoading, true)
		if c.conf.DumpReadAsync {
			go fn()
		} else {
			fn()
		}
	}

	return nil
}

func (c *cache[T]) ensureValue(t T) T {
	typ := reflect.TypeOf(t)
	if typ != nil && typ.Kind() == reflect.Ptr {
		newPtr := reflect.New(typ.Elem())
		return newPtr.Interface().(T)
	}
	return t
}
