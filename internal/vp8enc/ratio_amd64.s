//go:build !purego

#include "textflag.h"

DATA ratioK<>+0(SB)/8, $1.0
DATA ratioK<>+8(SB)/8, $4503599627370496.0
GLOBL ratioK<>(SB), RODATA|NOPTR, $16

// func ssimRatiosSIMD(out *[100]float64, k int, s *planeSums, y, yy, xy, w *[100]uint32)
//
// The sums and their products are whole numbers of 34 bits at most, and the
// factors of the numerator and the denominator, exact as float64, have
// products of less than 2^63: rounded by VMULPD as the conversion of the
// product would round it.
TEXT ·ssimRatiosSIMD(SB), NOSPLIT, $0-56
	MOVQ out+0(FP), DI
	MOVQ k+8(FP), CX
	MOVQ s+16(FP), SI
	MOVQ y+24(FP), R8
	MOVQ yy+32(FP), R9
	MOVQ xy+40(FP), R10
	MOVQ w+48(FP), R11
	VBROADCASTSD ratioK<>+0(SB), Y15
	VBROADCASTSD ratioK<>+8(SB), Y14
	VPXOR Y13, Y13, Y13
	XORQ BX, BX
four:
	VPMOVZXDQ (R11)(BX*4), Y0 // n
	VPMOVZXDQ (SI)(BX*4), Y1 // x
	VPMOVZXDQ (R8)(BX*4), Y2 // y
	VPMULUDQ Y0, Y0, Y3 // n^2
	VPMULUDQ Y2, Y2, Y4 // y^2
	VPMOVZXDQ 800(SI)(BX*4), Y5
	VPADDQ Y4, Y5, Y5 // x^2 + y^2
	VPMULUDQ Y1, Y2, Y6 // x*y
	VPSLLQ $6, Y3, Y7 // 64 n^2
	VPCMPGTQ Y5, Y7, Y12 // too dark to matter
	VPSLLQ $2, Y3, Y8
	VPSLLQ $4, Y3, Y9
	VPSUBQ Y8, Y7, Y7 // 60 n^2
	VPADDQ Y8, Y9, Y8 // 20 n^2
	VPMOVZXDQ (R10)(BX*4), Y9
	VPMULUDQ Y0, Y9, Y9
	VPSUBQ Y6, Y9, Y9 // sxy
	VPCMPGTQ Y13, Y9, Y10
	VPAND Y10, Y9, Y9
	VPADDQ Y9, Y9, Y9
	VPADDQ Y7, Y9, Y9
	VPSRLQ $8, Y9, Y9
	VPADDQ Y6, Y6, Y6
	VPADDQ Y8, Y6, Y6
	VPMOVZXDQ (R9)(BX*4), Y10
	VPMULUDQ Y0, Y10, Y10
	VPSUBQ Y4, Y10, Y10 // syy
	VPADDQ 1200(SI)(BX*8), Y10, Y10
	VPADDQ Y7, Y10, Y10
	VPSRLQ $8, Y10, Y10
	VPADDQ Y8, Y5, Y5
	// Whole numbers below 2^52 to float64.
	VPOR Y14, Y6, Y6
	VSUBPD Y14, Y6, Y6
	VPOR Y14, Y9, Y9
	VSUBPD Y14, Y9, Y9
	VPOR Y14, Y5, Y5
	VSUBPD Y14, Y5, Y5
	VPOR Y14, Y10, Y10
	VSUBPD Y14, Y10, Y10
	VMULPD Y9, Y6, Y6
	VMULPD Y10, Y5, Y5
	VDIVPD Y5, Y6, Y6
	VBLENDVPD Y12, Y15, Y6, Y6
	VMOVUPD Y6, (DI)(BX*8)
	ADDQ $4, BX
	CMPQ BX, CX
	JLT four
	VZEROUPPER
	RET
