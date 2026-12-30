// The fast mark with AVX2: the numbers of the Go code to the bit, none
// fused.

//go:build amd64 && !purego

#include "go_asm.h"
#include "textflag.h"

DATA fmK<>+0(SB)/4, $0x37d1b717 // 1 / 40000
DATA fmK<>+4(SB)/4, $0.1875 // nvfTheta
DATA fmK<>+8(SB)/4, $1.0
DATA fmK<>+12(SB)/4, $0.04 // 1 / 25
DATA fmK<>+16(SB)/4, $255.0
DATA fmK<>+20(SB)/4, $0.25 // 1 / shiftTexture
DATA fmK<>+24(SB)/4, $0.5
DATA fmK<>+28(SB)/4, $0.3
DATA fmK<>+32(SB)/4, $1024.5
DATA fmK<>+36(SB)/4, $1024
DATA fmK<>+40(SB)/4, $25
DATA fmK<>+44(SB)/4, $0x000f4b26 // 38, 75, 15, 0: luma8
DATA fmK<>+48(SB)/4, $0x00010001
DATA fmK<>+52(SB)/4, $8
GLOBL fmK<>(SB), RODATA|NOPTR, $56

// The sum of the five numbers from each on.
#define FIVEW(base, out) \
	VMOVDQU (base)(BX*2), out \
	VPADDW 2(base)(BX*2), out, out \
	VPADDW 4(base)(BX*2), out, out \
	VPADDW 6(base)(BX*2), out, out \
	VPADDW 8(base)(BX*2), out, out

// func fastMarkSIMD(dst, src *byte, sum, lo, hi *uint16, sum2 *uint32, f *float32, a *fastAmp, n int)
TEXT ·fastMarkSIMD(SB), NOSPLIT, $0-72
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ sum+16(FP), R8
	MOVQ lo+24(FP), R9
	MOVQ hi+32(FP), R10
	MOVQ sum2+40(FP), R11
	MOVQ f+48(FP), R12
	MOVQ a+56(FP), DX
	MOVQ n+64(FP), CX
	VPXOR Y15, Y15, Y15
	VBROADCASTSS fmK<>+8(SB), Y14
	VBROADCASTSS fmK<>+12(SB), Y13
	VBROADCASTSS fastAmp_busy(DX), Y12
	VBROADCASTSS fastAmp_span(DX), Y11
	VBROADCASTSS fmK<>+24(SB), Y10
	VPBROADCASTD fmK<>+40(SB), Y9
	VBROADCASTSS fmK<>+0(SB), Y8
	XORQ BX, BX
fmloop:
	FIVEW(R8, X0)
	VPMOVZXWD X0, Y0
	VMOVDQU (R11)(BX*4), Y1
	VPADDD 4(R11)(BX*4), Y1, Y1
	VPADDD 8(R11)(BX*4), Y1, Y1
	VPADDD 12(R11)(BX*4), Y1, Y1
	VPADDD 16(R11)(BX*4), Y1, Y1
	VPMULLD Y0, Y0, Y0
	VPMULLD Y9, Y1, Y1
	VPSUBD Y0, Y1, Y1
	VCVTDQ2PS Y1, Y1
	VMULPS Y8, Y1, Y1 // v
	VBROADCASTSS fmK<>+4(SB), Y2
	VMULPS Y2, Y1, Y2
	VADDPS Y2, Y14, Y2
	VDIVPS Y2, Y11, Y2
	VSUBPS Y2, Y12, Y2 // amp
	FIVEW(R9, X3)
	VPMOVZXWD X3, Y3
	VCVTDQ2PS Y3, Y3
	VMULPS Y13, Y3, Y3 // mlo
	FIVEW(R10, X4)
	VPMOVZXWD X4, Y4
	VCVTDQ2PS Y4, Y4
	VMULPS Y13, Y4, Y4
	VBROADCASTSS fmK<>+16(SB), Y5
	VSUBPS Y4, Y5, Y4 // top
	VBROADCASTSS fmK<>+20(SB), Y5
	VMULPS Y5, Y1, Y1
	VADDPS Y1, Y14, Y1
	VDIVPS Y1, Y10, Y1
	VADDPS Y1, Y10, Y1 // share
	VSUBPS Y3, Y2, Y5
	VMAXPS Y15, Y5, Y5
	VSUBPS Y4, Y2, Y6
	VMAXPS Y15, Y6, Y6
	VSUBPS Y6, Y5, Y5
	VMULPS Y5, Y1, Y1 // shift
	VADDPS Y1, Y3, Y3
	VSUBPS Y1, Y4, Y4
	VMINPS Y4, Y3, Y3 // room
	VMAXPS Y15, Y3, Y3
	VBROADCASTSS fmK<>+28(SB), Y5
	VADDPS Y5, Y3, Y3
	VMINPS Y3, Y2, Y2 // amp
	VMULPS (R12)(BX*4), Y2, Y2
	VADDPS Y2, Y1, Y1
	VBROADCASTSS fmK<>+32(SB), Y5
	VADDPS Y5, Y1, Y1
	VCVTTPS2DQ Y1, Y1
	VPBROADCASTD fmK<>+36(SB), Y5
	VPSUBD Y5, Y1, Y1 // what is added
	VPSLLD $16, Y1, Y2
	VPSRLD $16, Y2, Y3 // d, 0
	VPOR Y2, Y3, Y2 // d, d
	VPUNPCKLDQ Y3, Y2, Y4
	VPUNPCKHDQ Y3, Y2, Y5
	VMOVDQU (SI)(BX*4), Y0
	VPUNPCKLBW Y15, Y0, Y1
	VPUNPCKHBW Y15, Y0, Y0
	VPADDW Y4, Y1, Y1
	VPADDW Y5, Y0, Y0
	VPACKUSWB Y0, Y1, Y0
	VMOVDQU Y0, (DI)(BX*4)
	ADDQ $8, BX
	CMPQ BX, CX
	JLT fmloop
	VZEROUPPER
	RET

// The luma8 of the pixels px.
#define LUMA8(px, out) \
	VPMADDUBSW Y15, px, out \
	VPMADDWD Y14, out, out \
	VPADDD Y13, out, out \
	VPSRLD $4, out, out

// The numbers of 32 bits of Y8 added to those of 16 at base.
#define ADDW(base) \
	VEXTRACTI128 $1, Y8, X9 \
	VPACKSSDW X9, X8, X8 \
	VPADDW (base)(BX*2), X8, X8 \
	VMOVDQU X8, (base)(BX*2)

// func swapSIMD(sum, lo, hi *uint16, sum2 *uint32, old, in *byte, n int)
TEXT ·swapSIMD(SB), NOSPLIT, $0-56
	MOVQ sum+0(FP), R8
	MOVQ lo+8(FP), R9
	MOVQ hi+16(FP), R10
	MOVQ sum2+24(FP), R11
	MOVQ old+32(FP), SI
	MOVQ in+40(FP), DI
	MOVQ n+48(FP), CX
	VPBROADCASTD fmK<>+44(SB), Y15
	VPBROADCASTD fmK<>+48(SB), Y14
	VPBROADCASTD fmK<>+52(SB), Y13
	VPCMPEQD Y12, Y12, Y12
	VPSRLD $24, Y12, Y12
	XORQ BX, BX
swloop:
	VMOVDQU (SI)(BX*4), Y0
	VMOVDQU (DI)(BX*4), Y1
	LUMA8(Y0, Y2)
	LUMA8(Y1, Y3)
	VPSUBD Y2, Y3, Y8
	ADDW(R8)
	VPMADDWD Y2, Y2, Y2
	VPMADDWD Y3, Y3, Y3
	VPSUBD Y2, Y3, Y3
	VPADDD (R11)(BX*4), Y3, Y3
	VMOVDQU Y3, (R11)(BX*4)
	VPSRLD $8, Y0, Y2
	VPSRLD $16, Y0, Y3
	VPSRLD $8, Y1, Y4
	VPSRLD $16, Y1, Y5
	VPMINUB Y2, Y0, Y6
	VPMINUB Y3, Y6, Y6
	VPAND Y12, Y6, Y6
	VPMINUB Y4, Y1, Y7
	VPMINUB Y5, Y7, Y7
	VPAND Y12, Y7, Y7
	VPSUBD Y6, Y7, Y8
	ADDW(R9)
	VPMAXUB Y2, Y0, Y6
	VPMAXUB Y3, Y6, Y6
	VPAND Y12, Y6, Y6
	VPMAXUB Y4, Y1, Y7
	VPMAXUB Y5, Y7, Y7
	VPAND Y12, Y7, Y7
	VPSUBD Y6, Y7, Y8
	ADDW(R10)
	ADDQ $8, BX
	CMPQ BX, CX
	JLT swloop
	VZEROUPPER
	RET
