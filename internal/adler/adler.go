// Package adler is hash/adler32, the checksum of zlib streams, with a pass
// that takes 32 bytes at a time on processors with AVX2.
package adler

const (
	mod = 65521
	// most is how many bytes the pass takes between remainders at most:
	// the largest multiple of 32 for which the second sum, begun below
	// mod, stays within 32 bits.
	most = 5536
)

// Digest is a checksum being taken; New makes one.
type Digest uint32

// New returns the checksum of nothing.
func New() Digest { return 1 }

// Write adds p to the checksum.
func (d *Digest) Write(p []byte) (int, error) {
	n := len(p)
	*d = Digest(Update(uint32(*d), p))
	return n, nil
}

// Sum32 returns the checksum.
func (d *Digest) Sum32() uint32 { return uint32(*d) }

// Reset makes d the checksum of nothing.
func (d *Digest) Reset() { *d = 1 }

// Checksum returns the checksum of p.
func Checksum(p []byte) uint32 { return Update(1, p) }

// Update returns the checksum of what sum is that of, followed by p.
func Update(sum uint32, p []byte) uint32 {
	a, b := sum&0xffff, sum>>16
	if useSIMD {
		for len(p) >= 32 {
			n := min(len(p)&^31, most)
			a, b = sumsSIMD(a, b, &p[0], n)
			a %= mod
			b %= mod
			p = p[n:]
		}
	}
	for len(p) > 0 {
		q := p[:min(len(p), most)]
		p = p[len(q):]
		for ; len(q) >= 4; q = q[4:] {
			a += uint32(q[0])
			b += a
			a += uint32(q[1])
			b += a
			a += uint32(q[2])
			b += a
			a += uint32(q[3])
			b += a
		}
		for _, c := range q {
			a += uint32(c)
			b += a
		}
		a %= mod
		b %= mod
	}
	return b<<16 | a
}
