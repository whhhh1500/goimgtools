// The passes of CLAHE by histograms of columns (clahe.go) and of Median and
// Rank (rank.go) with AVX2: the same 16-bit counts, sixteen at a time, and
// the values of a rank, 32 at a time.

//go:build amd64 && !purego

#include "textflag.h"

// func claheSumSIMD(hist, cols *uint64, width int)
TEXT ·claheSumSIMD(SB), NOSPLIT, $0-24
	MOVQ hist+0(FP), DI
	MOVQ cols+8(FP), SI
	MOVQ width+16(FP), DX
	MOVQ $12, CX
csloop:
	VMOVDQU 0(DI), Y0
	VMOVDQU 32(DI), Y1
	VMOVDQU 64(DI), Y2
	VMOVDQU 96(DI), Y3
	MOVQ SI, AX
	MOVQ DX, BX
cscol:
	VPADDW 0(AX), Y0, Y0
	VPADDW 32(AX), Y1, Y1
	VPADDW 64(AX), Y2, Y2
	VPADDW 96(AX), Y3, Y3
	ADDQ $1536, AX
	DECQ BX
	JNZ cscol
	VMOVDQU Y0, 0(DI)
	VMOVDQU Y1, 32(DI)
	VMOVDQU Y2, 64(DI)
	VMOVDQU Y3, 96(DI)
	ADDQ $128, DI
	ADDQ $128, SI
	DECQ CX
	JNZ csloop
	VZEROUPPER
	RET

// STEP moves 32 counts at offset off: the column in added, the one gone
// taken off, the counts cut and summed, all and those to the level.
#define STEP(off) \
	VMOVDQU off(DI), Y2 \
	VMOVDQU off+32(DI), Y3 \
	VPADDW off(R9), Y2, Y2 \
	VPADDW off+32(R9), Y3, Y3 \
	VPSUBW off(SI), Y2, Y2 \
	VPSUBW off+32(SI), Y3, Y3 \
	VMOVDQU Y2, off(DI) \
	VMOVDQU Y3, off+32(DI) \
	VPMINUW Y15, Y2, Y2 \
	VPMINUW Y15, Y3, Y3 \
	VPADDW Y2, Y0, Y0 \
	VPADDW Y3, Y0, Y0 \
	VPAND off(R10), Y2, Y2 \
	VPAND off+32(R10), Y3, Y3 \
	VPADDW Y2, Y1, Y1 \
	VPADDW Y3, Y1, Y1

// func claheRunSIMD(res *uint16, hist, cols *uint64, src *byte, ramp *uint16, ahead, n int, lim uint32)
TEXT ·claheRunSIMD(SB), NOSPLIT, $0-60
	MOVQ res+0(FP), R8
	MOVQ hist+8(FP), DI
	MOVQ cols+16(FP), SI
	MOVQ src+24(FP), DX
	MOVQ ramp+32(FP), R11
	MOVQ ahead+40(FP), R9
	MOVQ n+48(FP), CX
	MOVL lim+56(FP), AX
	VMOVD AX, X15
	VPBROADCASTW X15, Y15
	VPCMPEQW Y14, Y14, Y14
	VPSRLW $15, Y14, Y14 // ones
	ADDQ SI, R9
	ADDQ $510, R11 // the ramp at level 0
	MOVQ $3, BX
crloop:
	MOVBLZX (DX), AX
	ADDQ AX, AX
	MOVQ R11, R10
	SUBQ AX, R10
	VPXOR Y0, Y0, Y0
	VPXOR Y1, Y1, Y1
	STEP(0)
	STEP(64)
	STEP(128)
	STEP(192)
	STEP(256)
	STEP(320)
	STEP(384)
	STEP(448)
	// Each sum across: at most the pixels of a window, below 2^15.
	VPMADDWD Y14, Y0, Y0
	VPMADDWD Y14, Y1, Y1
	VPHADDD Y1, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPADDD X1, X0, X0
	VPHADDD X0, X0, X0
	VPACKUSDW X0, X0, X0
	VMOVD X0, (R8)
	ADDQ $4, R8
	INCQ DX
	ADDQ $512, DI
	ADDQ $512, SI
	ADDQ $512, R9
	DECQ BX
	JNZ crloop
	MOVQ $3, BX
	INCQ DX
	SUBQ $1536, DI
	DECQ CX
	JNZ crloop
	VZEROUPPER
	RET

// func rankSIMD(dst *byte, rows **byte, size, n int, need uint32)
//
// The value of a rank is found bit by bit from the top: it is at least T
// when need or more of the window's values are. A bit that the smallest
// and largest value of every window here settle is not counted for.
// Y15 need, Y14 the value so far, Y13 the bit, Y12 the smallest, Y11 the
// largest, Y10 T, Y9 the count. The loops over a row, of a few instructions,
// are each in a cache line of their own: where the linker puts the function
// made Median(7) 0.58s or 0.80s (Alder Lake).
TEXT ·rankSIMD(SB), NOSPLIT, $0-36
	MOVQ dst+0(FP), DI
	MOVQ rows+8(FP), SI
	MOVQ size+16(FP), DX
	MOVL need+32(FP), AX
	VMOVD AX, X15
	VPBROADCASTB X15, Y15
	XORQ BX, BX // bytes along
	LEAQ (SI)(DX*8), R9 // the end of rows
	MOVQ DX, R10
	SHLQ $2, R10 // bytes across a window
rloop:
	VPCMPEQB Y12, Y12, Y12
	VPXOR Y11, Y11, Y11
	MOVQ SI, R8
rmrow:
	MOVQ (R8), AX
	ADDQ BX, AX
	LEAQ (AX)(R10*1), CX
	PCALIGN $64
rmcol:
	VMOVDQU (AX), Y0
	VPMINUB Y0, Y12, Y12
	VPMAXUB Y0, Y11, Y11
	ADDQ $4, AX
	CMPQ AX, CX
	JNE rmcol
	ADDQ $8, R8
	CMPQ R8, R9
	JNE rmrow
	VPXOR Y14, Y14, Y14
	MOVL $0x80808080, R11
rbit:
	VMOVD R11, X13
	VPBROADCASTD X13, Y13
	VPOR Y13, Y14, Y10
	VPMAXUB Y10, Y12, Y1
	VPCMPEQB Y12, Y1, Y1 // T at most the smallest: the bit is set
	VPMAXUB Y10, Y11, Y2
	VPCMPEQB Y11, Y2, Y2 // T at most the largest
	VPANDN Y2, Y1, Y3
	VPTEST Y3, Y3
	JZ rset
	VPXOR Y9, Y9, Y9
	MOVQ SI, R8
rrow:
	MOVQ (R8), AX
	ADDQ BX, AX
	LEAQ (AX)(R10*1), CX
	PCALIGN $64
rcol:
	VMOVDQU (AX), Y0
	VPMAXUB Y0, Y10, Y1
	VPCMPEQB Y0, Y1, Y1
	VPSUBB Y1, Y9, Y9
	ADDQ $4, AX
	CMPQ AX, CX
	JNE rcol
	ADDQ $8, R8
	CMPQ R8, R9
	JNE rrow
	VPMAXUB Y15, Y9, Y1
	VPCMPEQB Y9, Y1, Y1
rset:
	VPAND Y13, Y1, Y1
	VPOR Y1, Y14, Y14
	SHRL $1, R11
	TESTL $0x80808080, R11
	JZ rbit
	VMOVDQU Y14, (DI)(BX*1)
	ADDQ $32, BX
	DECQ n+24(FP)
	JNZ rloop
	VZEROUPPER
	RET

// func tapsSIMD(dst, cur *byte, taps **byte, k *int32, nt, n int, scale, offset float64, plain bool)
//
// Sixteen bytes at a time: the products of the taps summed in 32 bits, and
// the sums packed as they are, or divided and offset in double precision
// and cut down to whole levels.
TEXT ·tapsSIMD(SB), NOSPLIT, $0-65
	MOVQ dst+0(FP), DI
	MOVQ cur+8(FP), SI
	MOVQ taps+16(FP), R8
	MOVQ k+24(FP), R9
	MOVQ nt+32(FP), R10
	MOVQ n+40(FP), CX
	VBROADCASTSD scale+48(FP), Y14
	VBROADCASTSD offset+56(FP), Y13
	MOVL $255, AX
	VCVTSI2SDL AX, X12, X12
	VBROADCASTSD X12, Y12
	VPXOR Y11, Y11, Y11
	VPCMPEQD Y10, Y10, Y10
	VPSLLD $24, Y10, Y10 // the alpha of each pixel
	XORQ BX, BX
tploop:
	VPXOR Y0, Y0, Y0
	VPXOR Y1, Y1, Y1
	XORQ DX, DX
	PCALIGN $64
tptap:
	MOVQ (R8)(DX*8), AX
	VPBROADCASTD (R9)(DX*4), Y4
	VPMOVZXBD (AX)(BX*1), Y2
	VPMOVZXBD 8(AX)(BX*1), Y3
	VPMADDWD Y4, Y2, Y2
	VPMADDWD Y4, Y3, Y3
	VPADDD Y2, Y0, Y0
	VPADDD Y3, Y1, Y1
	INCQ DX
	CMPQ DX, R10
	JNE tptap
	CMPB plain+64(FP), $0
	JNE tppack
#define CUT(Y, X, YA, XA, YB, XB) \
	VEXTRACTI128 $1, Y, XB \
	VCVTDQ2PD X, YA \
	VCVTDQ2PD XB, YB \
	VDIVPD Y14, YA, YA \
	VDIVPD Y14, YB, YB \
	VADDPD Y13, YA, YA \
	VADDPD Y13, YB, YB \
	VMINPD YA, Y12, YA \
	VMINPD YB, Y12, YB \
	VMAXPD YA, Y11, YA \
	VMAXPD YB, Y11, YB \
	VCVTTPD2DQY YA, XA \
	VCVTTPD2DQY YB, XB \
	VINSERTI128 $1, XB, YA, Y
	CUT(Y0, X0, Y2, X2, Y3, X3)
	CUT(Y1, X1, Y2, X2, Y3, X3)
tppack:
	VPACKSSDW Y1, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSWB X1, X0, X0
	VMOVDQU (SI)(BX*1), X1
	VPBLENDVB X10, X1, X0, X0
	VMOVDQU X0, (DI)(BX*1)
	ADDQ $16, BX
	SUBQ $16, CX
	JNZ tploop
	VZEROUPPER
	RET

// func kernelTapsSIMD(dst, cur *byte, rows **byte, k *float32, size, n int, offset float32, alpha uint32)
//
// Eight bytes at a time, in single precision: from the offset on each
// row's products, added from the left, are added, the first row first.
TEXT ·kernelTapsSIMD(SB), NOSPLIT, $0-56
	MOVQ dst+0(FP), DI
	MOVQ cur+8(FP), SI
	MOVQ rows+16(FP), R8
	MOVQ size+32(FP), R10
	MOVQ n+40(FP), CX
	VBROADCASTSS offset+48(FP), Y14
	MOVL $255, AX
	VCVTSI2SSL AX, X13, X13
	VBROADCASTSS X13, Y13
	VPXOR Y12, Y12, Y12
	MOVL alpha+52(FP), AX
	VMOVD AX, X11
	VPBROADCASTD X11, X11
	XORQ BX, BX
ktloop:
	VMOVAPS Y14, Y0
	MOVQ k+24(FP), R9
	XORQ DX, DX
ktrow:
	MOVQ (R8)(DX*8), AX
	ADDQ BX, AX
	VPMOVZXBD (AX), Y1
	VCVTDQ2PS Y1, Y1
	VBROADCASTSS (R9), Y3
	VMULPS Y3, Y1, Y1
	MOVQ $1, R11
	PCALIGN $64
kttap:
	VPMOVZXBD (AX)(R11*4), Y2
	VCVTDQ2PS Y2, Y2
	VBROADCASTSS (R9)(R11*4), Y3
	VMULPS Y3, Y2, Y2
	VADDPS Y2, Y1, Y1
	INCQ R11
	CMPQ R11, R10
	JNE kttap
	VADDPS Y1, Y0, Y0
	LEAQ (R9)(R10*4), R9
	INCQ DX
	CMPQ DX, R10
	JNE ktrow
	// Kept within 0 to 255 (a sum that is no number, of weights past the
	// range, is 0) and its fraction dropped.
	VMAXPS Y12, Y0, Y0
	VMINPS Y13, Y0, Y0
	VCVTTPS2DQ Y0, Y0
	VPACKSSDW Y0, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VPACKUSWB X0, X0, X0
	VMOVQ (SI)(BX*1), X1
	VPBLENDVB X11, X1, X0, X0
	VMOVQ X0, (DI)(BX*1)
	ADDQ $8, BX
	SUBQ $8, CX
	JNZ ktloop
	VZEROUPPER
	RET

// func blendSIMD(d, c *byte, f float32, n int)
//
// Eight bytes at a time: d becomes d + f*(c-d), as blend works it out.
TEXT ·blendSIMD(SB), NOSPLIT, $0-32
	MOVQ d+0(FP), DI
	MOVQ c+8(FP), SI
	VBROADCASTSS f+16(FP), Y14
	MOVQ n+24(FP), CX
	MOVL $255, AX
	VCVTSI2SSL AX, X13, X13
	VBROADCASTSS X13, Y13
	VPXOR Y12, Y12, Y12
bdloop:
	VPMOVZXBD (DI), Y0
	VPMOVZXBD (SI), Y1
	VPSUBD Y0, Y1, Y1
	VCVTDQ2PS Y0, Y0
	VCVTDQ2PS Y1, Y1
	VMULPS Y14, Y1, Y1
	VADDPS Y1, Y0, Y0
	VMAXPS Y12, Y0, Y0
	VMINPS Y13, Y0, Y0
	VCVTTPS2DQ Y0, Y0
	VPACKSSDW Y0, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VPACKUSWB X0, X0, X0
	VMOVQ X0, (DI)
	ADDQ $8, DI
	ADDQ $8, SI
	SUBQ $8, CX
	JNZ bdloop
	VZEROUPPER
	RET

// Words 0 to 2 of each half paired with words 3 to 5; each half's first
// words of dwords.
DATA cubePair<>+0(SB)/8, $0x0908030207060100
DATA cubePair<>+8(SB)/8, $0x808080800b0a0504
DATA cubePair<>+16(SB)/8, $0x0908030207060100
DATA cubePair<>+24(SB)/8, $0x808080800b0a0504
GLOBL cubePair<>(SB), RODATA|NOPTR, $32

// func cubeSIMD(px *byte, n int, table *int16, steps *[3][256]cubeStep, row, plane int)
//
// A pixel at a time: the four pairs of points along red, then the two
// along green, then the one along blue. a + (b-a)*s/32768 is a plus the sum
// of the products of a and b with the weights -s and s, shifted.
TEXT ·cubeSIMD(SB), NOSPLIT, $0-48
	MOVQ px+0(FP), DI
	MOVQ n+8(FP), CX
	MOVQ table+16(FP), SI
	MOVQ steps+24(FP), R8
	MOVQ row+32(FP), R9
	MOVQ plane+40(FP), R10
	VMOVDQU cubePair<>(SB), Y15
	MOVL $32, AX
	VMOVD AX, X14
	VPBROADCASTD X14, X14
	MOVL $0xffffffff, R13 // no colour: its alpha is not 0
	MOVL $0, R14
cbloop:
	MOVL (DI), DX
	MOVL DX, R15
	ANDL $0xff000000, R15
	XORL R15, DX // the colour
	CMPL DX, R13
	JEQ cbput // the one before's
	MOVL DX, R13
	MOVBLZX DL, AX
	MOVBLZX DH, BX
	SHRL $16, DX
	MOVL (R8)(AX*8), R11
	ADDL 2048(R8)(BX*8), R11
	ADDL 4096(R8)(DX*8), R11
	VPBROADCASTD 4(R8)(AX*8), Y11
	VPBROADCASTD 2052(R8)(BX*8), Y12
	VPBROADCASTD 4100(R8)(DX*8), X13
	ADDQ SI, R11
	LEAQ (R11)(R10*1), R12
	VMOVDQU (R11), X0
	VINSERTI128 $1, (R11)(R9*1), Y0, Y0
	VMOVDQU (R12), X1
	VINSERTI128 $1, (R12)(R9*1), Y1, Y1
	VPSHUFB Y15, Y0, Y0
	VPSHUFB Y15, Y1, Y1
	VPMADDWD Y11, Y0, Y2
	VPMADDWD Y11, Y1, Y3
	VPSLLD $16, Y0, Y0
	VPSLLD $16, Y1, Y1
	VPSRAD $16, Y0, Y0
	VPSRAD $16, Y1, Y1
	VPSRAD $15, Y2, Y2
	VPSRAD $15, Y3, Y3
	VPADDD Y2, Y0, Y0 // rows 0 and 1 of the plane below
	VPADDD Y3, Y1, Y1 // of the plane above
	VPERM2I128 $0x20, Y1, Y0, Y2 // the rows 0
	VPERM2I128 $0x31, Y1, Y0, Y3 // the rows 1
	VPSLLD $16, Y3, Y3
	VPBLENDW $0xaa, Y3, Y2, Y3
	VPMADDWD Y12, Y3, Y3
	VPSRAD $15, Y3, Y3
	VPADDD Y3, Y2, Y2 // the two planes
	VEXTRACTI128 $1, Y2, X3
	VPSLLD $16, X3, X3
	VPBLENDW $0xaa, X3, X2, X3
	VPMADDWD X13, X3, X3
	VPSRAD $15, X3, X3
	VPADDD X3, X2, X2
	VPADDD X14, X2, X2
	VPSRAD $6, X2, X2
	VPACKSSDW X2, X2, X2
	VPACKUSWB X2, X2, X2
	VMOVD X2, R14
	ANDL $0xffffff, R14
cbput:
	ORL R14, R15
	MOVL R15, (DI)
	ADDQ $4, DI
	DECQ CX
	JNZ cbloop
	VZEROUPPER
	RET

// func mildSIMD(out, up, mid, down *byte, n int, alpha bool)
//
// Sixteen bytes at a time: 32 times the middle less its eight neighbours,
// over 24 to the nearest (what is below 0 comes out 0).
TEXT ·mildSIMD(SB), NOSPLIT, $0-41
	MOVQ out+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ mid+16(FP), DX
	MOVQ down+24(FP), R8
	MOVQ n+32(FP), CX
	MOVL $12, AX
	VMOVD AX, X15
	VPBROADCASTW X15, Y15
	MOVL $43691, AX
	VMOVD AX, X14
	VPBROADCASTW X14, Y14
	VMOVDQU mildAlpha<>(SB), X13
miloop:
	VPMOVZXBW -4(SI), Y0
	VPMOVZXBW (SI), Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW 4(SI), Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW -4(DX), Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW 4(DX), Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW -4(R8), Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW (R8), Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW 4(R8), Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW (DX), Y1
	VPSLLW $5, Y1, Y1
	VPSUBUSW Y0, Y1, Y1
	VPADDW Y15, Y1, Y1
	VPMULHUW Y14, Y1, Y1
	VPSRLW $4, Y1, Y1
	VEXTRACTI128 $1, Y1, X2
	VPACKUSWB X2, X1, X1
	CMPB alpha+40(FP), $0
	JEQ miput
	VPSHUFB X13, X1, X2
	VPMINUB X2, X1, X1
miput:
	VMOVDQU X1, (DI)
	ADDQ $16, SI
	ADDQ $16, DX
	ADDQ $16, R8
	ADDQ $16, DI
	SUBQ $16, CX
	JNZ miloop
	VZEROUPPER
	RET

DATA mildAlpha<>+0(SB)/8, $0x0707070703030303
DATA mildAlpha<>+8(SB)/8, $0x0f0f0f0f0b0b0b0b
GLOBL mildAlpha<>(SB), RODATA|NOPTR, $16
