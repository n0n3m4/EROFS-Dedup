package main

/*
#cgo CFLAGS: -I${SRCDIR}/third_party/lzma
#cgo !windows LDFLAGS: -l:liblzma.so.5
#cgo windows CFLAGS: -DLZMA_API_STATIC
#cgo windows LDFLAGS: -l:liblzma.a
#include <stdlib.h>
#include <lzma.h>

// The Go buffers are only referenced for the duration of the call.
static lzma_ret mlz_enc(lzma_stream *s, const lzma_options_lzma *o,
		const uint8_t *in, size_t inlen, uint8_t *out, size_t outlen) {
	lzma_ret r = lzma_microlzma_encoder(s, o);
	if (r != LZMA_OK)
		return r;
	s->next_in = in; s->avail_in = inlen;
	s->next_out = out; s->avail_out = outlen;
	r = lzma_code(s, LZMA_FINISH);
	s->next_in = NULL; s->next_out = NULL;
	return r;
}

static lzma_ret mlz_dec(const uint8_t *in, size_t inlen, uint8_t *out, size_t outlen, uint32_t dict) {
	lzma_stream s = LZMA_STREAM_INIT;
	lzma_ret r = lzma_microlzma_decoder(&s, inlen, outlen, 1, dict);
	if (r != LZMA_OK)
		return r;
	s.next_in = in; s.avail_in = inlen;
	s.next_out = out; s.avail_out = outlen;
	r = lzma_code(&s, LZMA_FINISH);
	if (r == LZMA_STREAM_END && s.total_out != outlen)
		r = LZMA_DATA_ERROR;
	lzma_end(&s);
	return r;
}

// .xz input (-repack): multi-threaded, concatenated streams like xz -d.
static lzma_ret xz_init(lzma_stream *s, uint32_t threads) {
	lzma_mt mt = {0};
	mt.flags = LZMA_CONCATENATED;
	mt.threads = threads;
	mt.memlimit_threading = lzma_physmem() / 4;
	mt.memlimit_stop = UINT64_MAX;
	return lzma_stream_decoder_mt(s, &mt);
}

static lzma_ret xz_code(lzma_stream *s, const uint8_t *in, size_t inlen, size_t *inused,
		uint8_t *out, size_t outlen, size_t *outused, int finish) {
	s->next_in = in; s->avail_in = inlen;
	s->next_out = out; s->avail_out = outlen;
	lzma_ret r = lzma_code(s, finish ? LZMA_FINISH : LZMA_RUN);
	*inused = inlen - s->avail_in; *outused = outlen - s->avail_out;
	s->next_in = NULL; s->next_out = NULL;
	return r;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"unsafe"
)

// encoder is one MicroLZMA stream, owned by a single worker goroutine.
type encoder struct {
	s   *C.lzma_stream
	opt *C.lzma_options_lzma
}

func newEncoder(preset int, extreme bool, dict int) (*encoder, error) {
	e := &encoder{
		s:   (*C.lzma_stream)(C.calloc(1, C.sizeof_lzma_stream)),
		opt: (*C.lzma_options_lzma)(C.calloc(1, C.sizeof_lzma_options_lzma)),
	}
	p := C.uint32_t(preset)
	if extreme {
		p |= C.LZMA_PRESET_EXTREME
	}
	if C.lzma_lzma_preset(e.opt, p) != 0 {
		e.close()
		return nil, fmt.Errorf("bad lzma preset %d", preset)
	}
	e.opt.dict_size = C.uint32_t(dict)
	return e, nil
}

// compress MicroLZMA-encodes src into dst. ok is false when the result would
// not be smaller than src (dst too small to hold all of it).
func (e *encoder) compress(dst, src []byte) (n int, ok bool, err error) {
	r := C.mlz_enc(e.s, e.opt, (*C.uint8_t)(unsafe.Pointer(&src[0])), C.size_t(len(src)),
		(*C.uint8_t)(unsafe.Pointer(&dst[0])), C.size_t(len(dst)))
	if r != C.LZMA_STREAM_END {
		return 0, false, fmt.Errorf("lzma encoder error %d", int(r))
	}
	n = int(e.s.total_out)
	return n, int(e.s.total_in) == len(src) && n < len(src), nil
}

func (e *encoder) close() {
	C.lzma_end(e.s)
	C.free(unsafe.Pointer(e.s))
	C.free(unsafe.Pointer(e.opt))
}

// decompress decodes one MicroLZMA pcluster (reindex, tests).
func decompress(src []byte, ulen, dict int) ([]byte, error) {
	out := make([]byte, ulen)
	r := C.mlz_dec((*C.uint8_t)(unsafe.Pointer(&src[0])), C.size_t(len(src)),
		(*C.uint8_t)(unsafe.Pointer(&out[0])), C.size_t(ulen), C.uint32_t(dict))
	if r != C.LZMA_STREAM_END {
		return nil, fmt.Errorf("lzma decoder error %d", int(r))
	}
	return out, nil
}

// xzReader decompresses an .xz stream (xz -d semantics: checks verified,
// concatenated streams and stream padding accepted).
type xzReader struct {
	s        *C.lzma_stream
	r        io.Reader
	buf, in  []byte
	eof, end bool
}

func newXZReader(r io.Reader, threads int) (*xzReader, error) {
	z := &xzReader{s: (*C.lzma_stream)(C.calloc(1, C.sizeof_lzma_stream)), r: r, buf: make([]byte, 1<<20)}
	if ret := C.xz_init(z.s, C.uint32_t(threads)); ret != C.LZMA_OK {
		z.Close()
		return nil, fmt.Errorf("xz decoder init error %d", int(ret))
	}
	return z, nil
}

func (z *xzReader) Read(p []byte) (int, error) {
	if z.end {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if len(z.in) == 0 && !z.eof {
			n, err := z.r.Read(z.buf)
			z.in = z.buf[:n]
			if err == io.EOF {
				z.eof = true
			} else if err != nil {
				return 0, err
			}
		}
		var in *C.uint8_t
		if len(z.in) > 0 {
			in = (*C.uint8_t)(unsafe.Pointer(&z.in[0]))
		}
		var nin, nout C.size_t
		finish := C.int(0)
		if z.eof && len(z.in) == 0 {
			finish = 1
		}
		ret := C.xz_code(z.s, in, C.size_t(len(z.in)), &nin,
			(*C.uint8_t)(unsafe.Pointer(&p[0])), C.size_t(len(p)), &nout, finish)
		z.in = z.in[nin:]
		switch {
		case ret == C.LZMA_STREAM_END:
			z.end = true
		case ret == C.LZMA_BUF_ERROR && finish == 1:
			return int(nout), errors.New("xz: truncated input")
		case ret != C.LZMA_OK:
			return int(nout), fmt.Errorf("xz decoder error %d", int(ret))
		}
		if nout > 0 || z.end {
			return int(nout), nil
		}
	}
}

func (z *xzReader) Close() error {
	C.lzma_end(z.s)
	C.free(unsafe.Pointer(z.s))
	return nil
}
