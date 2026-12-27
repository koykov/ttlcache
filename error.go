package ttlcache

import "errors"

var (
	ErrOK               error = nil
	ErrNoConfig               = errors.New("no config provided")
	ErrBadCache               = errors.New("cache uninitialized, use New()")
	ErrCacheClosed            = errors.New("cache closed")
	ErrNoHasher               = errors.New("no hasher provided")
	ErrNoBuckets              = errors.New("buckets must be greater than zero")
	ErrBadSize                = errors.New("size must be greater than buckets count")
	ErrBadTTL                 = errors.New("TTL must be non-negative")
	ErrShortTTL               = errors.New("TTL must be greater than one second")
	ErrBadEvictInterval       = errors.New("evict interval must be non-negative")
	ErrBadDumpConfig          = errors.New("dump writer/encoder or reader/decoder must be set together")
	ErrLoading                = errors.New("cache is loading from dump")
	ErrNotFound               = errors.New("entry not found")
	ErrExpire                 = errors.New("entry expired")
	ErrOverflow               = errors.New("cache overflow")
)
