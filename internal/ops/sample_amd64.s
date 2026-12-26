// The samplers of sample.go with AVX2.

//go:build amd64 && !purego

#include "go_asm.h"
#include "textflag.h"

// The channels of two pixels beside one another as words: pixels 0 and 1 in
// the low half, 2 and 3 in the high.
DATA samplePair<>+0(SB)/8, $0x8005800180048000
DATA samplePair<>+8(SB)/8, $0x8007800380068002
DATA samplePair<>+16(SB)/8, $0x800d8009800c8008
DATA samplePair<>+24(SB)/8, $0x800f800b800e800a
GLOBL samplePair<>(SB), RODATA|NOPTR, $32

DATA sampleK<>+0(SB)/8, $4096.0
DATA sampleK<>+8(SB)/8, $128.0
DATA sampleK<>+16(SB)/8, $1.0
DATA sampleK<>+24(SB)/8, $255.0
DATA sampleK<>+32(SB)/8, $0.01
DATA sampleK<>+40(SB)/8, $0x7fffffffffffffff
DATA sampleK<>+48(SB)/4, $1.0
DATA sampleK<>+52(SB)/4, $255.0
DATA sampleK<>+56(SB)/4, $2048
DATA sampleK<>+60(SB)/4, $0xff000000
GLOBL sampleK<>(SB), RODATA|NOPTR, $64

// START loads what PLACE needs.
#define START \
	MOVQ dst+0(FP), DI \
	MOVQ xs+8(FP), R8 \
	MOVQ ys+16(FP), R9 \
	MOVQ w+32(FP), DX \
	MOVQ window_px(DX), SI \
	VMOVQ window_org(DX), X14 \
	VMOVQ window_most(DX), X15 \
	VMOVDDUP window_half(DX), X13 \
	XORQ BX, BX

// PLACE goes to done if the pixels around point BX are not all in the
// window; else AX is where they start and X0 the fractions of the point.
#define PLACE(done) \
	VMOVSD (R8)(BX*8), X0 \
	VMOVHPD (R9)(BX*8), X0, X0 \
	VSUBPD X13, X0, X0 \
	VROUNDPD $1, X0, X1 \
	VCVTTPD2DQX X1, X2 \
	VSUBPD X1, X0, X0 \
	VPSUBD X14, X2, X2 \
	VPMINUD X15, X2, X3 \
	VPCMPEQD X2, X3, X3 \
	VMOVQ X3, AX \
	CMPQ AX, $-1 \
	JNE done \
	VMOVQ X2, AX \
	MOVQ AX, DX \
	SHRQ $32, DX \
	MOVL AX, AX \
	SHLQ $7, DX \
	LEAQ (DX)(AX*4), AX \
	ADDQ SI, AX

#define END \
	MOVQ BX, ret+40(FP) \
	VZEROUPPER \
	RET

// func bilinear12SIMD(dst *byte, xs, ys *float64, n int, w *window) int
TEXT ·bilinear12SIMD(SB), NOSPLIT, $0-48
	START
	VMOVDDUP sampleK<>+0(SB), X12
	VMOVDQU samplePair<>(SB), X11
	VPBROADCASTD sampleK<>+56(SB), X10
b1loop:
	PLACE(b1done)
	VMULPD X12, X0, X0
	VCVTTPD2DQX X0, X1
	VMOVQ X1, CX
	MOVL CX, R10 // X
	SHRQ $32, CX // Y
	MOVL CX, R11
	IMULL R10, R11
	SHRL $12, R11 // c4
	MOVL $4096, R12
	SUBL CX, R12
	IMULL R12, R10
	SHRL $12, R10 // c2
	SUBL R11, CX // c3
	SUBL R10, R12 // c1
	SHLL $16, R10
	ORL R12, R10
	SHLL $16, R11
	ORL CX, R11
	VMOVD R10, X6
	VPBROADCASTD X6, X6
	VMOVD R11, X7
	VPBROADCASTD X7, X7
	VMOVQ (AX), X4
	VMOVQ 128(AX), X5
	VPSHUFB X11, X4, X4
	VPSHUFB X11, X5, X5
	VPMADDWD X6, X4, X4
	VPMADDWD X7, X5, X5
	VPADDD X5, X4, X4
	VPADDD X10, X4, X4
	VPSRLD $12, X4, X4
	VPACKSSDW X4, X4, X4
	VPACKUSWB X4, X4, X4
	VMOVD X4, CX
	ORL $0xff000000, CX
	MOVL CX, (DI)(BX*4)
	INCQ BX
	CMPQ BX, n+24(FP)
	JLT b1loop
b1done:
	END

// PLACES64 puts place64 of the fractions X0 in CX and R10.
#define PLACES64 \
	VMULPD X12, X0, X0 \
	VCVTTPD2DQX X0, X1 \
	VMOVQ X1, CX \
	MOVL CX, R10 \
	SHRQ $32, CX \
	INCL R10 \
	INCL CX \
	SHRL $1, R10 \
	SHRL $1, CX \
	XCHGL R10, CX

// ACROSS12 is a row of four pixels times the weights in Y7, rounded.
#define ACROSS12(off, Y, X, T) \
	VBROADCASTI128 off(AX), Y \
	VPSHUFB Y11, Y, Y \
	VPMADDWD Y7, Y, Y \
	VEXTRACTI128 $1, Y, T \
	VPADDD T, X, X \
	VPADDD X10, X, X \
	VPSRAD $12, X, X

// func bicubic12SIMD(dst *byte, xs, ys *float64, n int, w *window) int
TEXT ·bicubic12SIMD(SB), NOSPLIT, $0-48
	START
	VMOVDDUP sampleK<>+8(SB), X12
	VMOVDQU samplePair<>(SB), Y11
	VPBROADCASTD sampleK<>+56(SB), X10
	LEAQ ·catmull16(SB), R11
b2loop:
	PLACE(b2done)
	PLACES64
	VPBROADCASTD (R11)(CX*8), X7
	VPBROADCASTD 4(R11)(CX*8), X8
	VINSERTI128 $1, X8, Y7, Y7 // weights 0 and 1, and 2 and 3
	ACROSS12(0, Y1, X1, X5)
	ACROSS12(128, Y2, X2, X5)
	ACROSS12(256, Y3, X3, X5)
	ACROSS12(384, Y4, X4, X5)
	VPSLLD $16, X2, X2
	VPSLLD $16, X4, X4
	VPBLENDW $0xaa, X2, X1, X1
	VPBLENDW $0xaa, X4, X3, X3
	VPBROADCASTD (R11)(R10*8), X5
	VPBROADCASTD 4(R11)(R10*8), X6
	VPMADDWD X5, X1, X1
	VPMADDWD X6, X3, X3
	VPADDD X3, X1, X1
	VPADDD X10, X1, X1
	VPSRAD $12, X1, X1
	VPACKSSDW X1, X1, X1
	VPACKUSWB X1, X1, X1
	VMOVD X1, CX
	ORL $0xff000000, CX
	MOVL CX, (DI)(BX*4)
	INCQ BX
	CMPQ BX, n+24(FP)
	JLT b2loop
b2done:
	END

// PREMUL is the pixel at off premultiplied in single precision, in doubles.
#define PREMUL(off, X, Y) \
	VPMOVZXBD off(AX), X \
	VCVTDQ2PS X, X \
	MOVBLZX off+3(AX), DX \
	VBROADCASTSS (R13)(DX*4), X9 \
	VBLENDPS $8, X11, X9, X9 \
	VMULPS X9, X, X \
	VCVTPS2PD X, Y

// UNPREMUL is unpremultiply of the pixel in X1 into point BX's.
#define UNPREMUL \
	VPERMILPS $0xff, X1, X2 \
	VCVTSS2SD X2, X2, X2 \
	VMOVSD sampleK<>+24(SB), X3 \
	VDIVSD X2, X3, X3 \
	VCVTSD2SS X3, X3, X3 \
	VMOVSD sampleK<>+40(SB), X4 \
	VANDPD X4, X2, X4 \
	VCMPSD $13, sampleK<>+32(SB), X4, X4 \
	VANDPS X4, X3, X3 \
	VBROADCASTSS X3, X3 \
	VMULPS X3, X1, X3 \
	VBLENDPS $8, X1, X3, X1 \
	VXORPS X2, X2, X2 \
	VMAXPS X2, X1, X1 \
	VMINPS X10, X1, X1 \
	VCVTTPS2DQ X1, X1 \
	VPACKSSDW X1, X1, X1 \
	VPACKUSWB X1, X1, X1 \
	VMOVD X1, (DI)(BX*4)

// func bilinearFSIMD(dst *byte, xs, ys *float64, n int, w *window) int
TEXT ·bilinearFSIMD(SB), NOSPLIT, $0-48
	START
	VMOVDDUP sampleK<>+16(SB), X12
	VBROADCASTSS sampleK<>+48(SB), X11
	VBROADCASTSS sampleK<>+52(SB), X10
	LEAQ ·alphas(SB), R13
b3loop:
	PLACE(b3done)
	VSUBPD X0, X12, X1
	VUNPCKHPD X0, X0, X2
	VUNPCKHPD X1, X1, X3
	VBROADCASTSD X0, Y0 // X
	VBROADCASTSD X1, Y1 // Xd
	VBROADCASTSD X2, Y2 // Y
	VBROADCASTSD X3, Y3 // Yd
	VMULPD Y3, Y1, Y4
	VMULPD Y3, Y0, Y5
	VMULPD Y2, Y1, Y6
	VMULPD Y2, Y0, Y7
	PREMUL(0, X1, Y1)
	VMULPD Y4, Y1, Y1
	PREMUL(4, X2, Y2)
	VMULPD Y5, Y2, Y2
	VADDPD Y2, Y1, Y1
	PREMUL(128, X2, Y2)
	VMULPD Y6, Y2, Y2
	VADDPD Y2, Y1, Y1
	PREMUL(132, X2, Y2)
	VMULPD Y7, Y2, Y2
	VADDPD Y2, Y1, Y1
	VCVTPD2PSY Y1, X1
	UNPREMUL
	INCQ BX
	CMPQ BX, n+24(FP)
	JLT b3loop
b3done:
	END

// ACROSSF is a row of four premultiplied pixels times the weights at CX.
#define ACROSSF(off, X, Y) \
	PREMUL(off, X, Y) \
	VBROADCASTSD (CX), Y8 \
	VMULPD Y8, Y, Y \
	PREMUL(off+4, X6, Y6) \
	VBROADCASTSD 8(CX), Y8 \
	VMULPD Y8, Y6, Y6 \
	VADDPD Y6, Y, Y \
	PREMUL(off+8, X6, Y6) \
	VBROADCASTSD 16(CX), Y8 \
	VMULPD Y8, Y6, Y6 \
	VADDPD Y6, Y, Y \
	PREMUL(off+12, X6, Y6) \
	VBROADCASTSD 24(CX), Y8 \
	VMULPD Y8, Y6, Y6 \
	VADDPD Y6, Y, Y \
	VCVTPD2PSY Y, X \
	VCVTPS2PD X, Y

// func bicubicFSIMD(dst *byte, xs, ys *float64, n int, w *window) int
TEXT ·bicubicFSIMD(SB), NOSPLIT, $0-48
	START
	VMOVDDUP sampleK<>+8(SB), X12
	VBROADCASTSS sampleK<>+48(SB), X11
	VBROADCASTSS sampleK<>+52(SB), X10
	LEAQ ·alphas(SB), R13
	LEAQ ·catmullF(SB), R11
b4loop:
	PLACE(b4done)
	PLACES64
	SHLQ $5, CX
	SHLQ $5, R10
	ADDQ R11, CX
	ADDQ R11, R10
	ACROSSF(0, X1, Y1)
	ACROSSF(128, X2, Y2)
	ACROSSF(256, X3, Y3)
	ACROSSF(384, X4, Y4)
	VBROADCASTSD (R10), Y8
	VMULPD Y8, Y1, Y1
	VBROADCASTSD 8(R10), Y8
	VMULPD Y8, Y2, Y2
	VADDPD Y2, Y1, Y1
	VBROADCASTSD 16(R10), Y8
	VMULPD Y8, Y3, Y3
	VADDPD Y3, Y1, Y1
	VBROADCASTSD 24(R10), Y8
	VMULPD Y8, Y4, Y4
	VADDPD Y4, Y1, Y1
	VCVTPD2PSY Y1, X1
	UNPREMUL
	INCQ BX
	CMPQ BX, n+24(FP)
	JLT b4loop
b4done:
	END

// PIXEL is the pixel at off in doubles.
#define PIXEL(off, X, Y) \
	VPMOVZXBD off(AX), X \
	VCVTDQ2PD X, Y

// func bilinear64SIMD(dst *byte, xs, ys *float64, n int, w *window) int
TEXT ·bilinear64SIMD(SB), NOSPLIT, $0-48
	START
b5loop:
	PLACE(b5done)
	VUNPCKHPD X0, X0, X7
	VBROADCASTSD X0, Y6
	VBROADCASTSD X7, Y7
	PIXEL(0, X1, Y1)
	PIXEL(4, X2, Y2)
	PIXEL(128, X3, Y3)
	PIXEL(132, X4, Y4)
	VSUBPD Y1, Y2, Y2
	VSUBPD Y3, Y4, Y4
	VMULPD Y6, Y2, Y2
	VMULPD Y6, Y4, Y4
	VADDPD Y2, Y1, Y1
	VADDPD Y4, Y3, Y3
	VSUBPD Y1, Y3, Y3
	VMULPD Y7, Y3, Y3
	VADDPD Y3, Y1, Y1
	VCVTTPD2DQY Y1, X1
	VPACKSSDW X1, X1, X1
	VPACKUSWB X1, X1, X1
	VMOVD X1, (DI)(BX*4)
	INCQ BX
	CMPQ BX, n+24(FP)
	JLT b5loop
b5done:
	END

// CUBIC puts in Y1 the cubic through Y1 to Y4 at D.
#define CUBIC(D) \
	VSUBPD Y1, Y2, Y5 \
	VSUBPD Y3, Y5, Y5 \
	VADDPD Y4, Y5, Y5 \
	VMULPD D, Y5, Y5 \
	VSUBPD Y2, Y1, Y0 \
	VADDPD Y0, Y0, Y0 \
	VADDPD Y3, Y0, Y0 \
	VSUBPD Y4, Y0, Y0 \
	VADDPD Y5, Y0, Y0 \
	VMULPD D, Y0, Y0 \
	VSUBPD Y1, Y3, Y3 \
	VADDPD Y0, Y3, Y3 \
	VMULPD D, Y3, Y3 \
	VADDPD Y3, Y2, Y1

#define ROW64(off, OUT) \
	PIXEL(off, X1, Y1) \
	PIXEL(off+4, X2, Y2) \
	PIXEL(off+8, X3, Y3) \
	PIXEL(off+12, X4, Y4) \
	CUBIC(Y6) \
	VMOVAPD Y1, OUT

// func bicubic64SIMD(dst *byte, xs, ys *float64, n int, w *window) int
TEXT ·bicubic64SIMD(SB), NOSPLIT, $0-48
	START
	VBROADCASTSD sampleK<>+24(SB), Y12
b6loop:
	PLACE(b6done)
	VUNPCKHPD X0, X0, X7
	VBROADCASTSD X0, Y6
	VBROADCASTSD X7, Y7
	ROW64(0, Y8)
	ROW64(128, Y9)
	ROW64(256, Y10)
	ROW64(384, Y4)
	VMOVAPD Y8, Y1
	VMOVAPD Y9, Y2
	VMOVAPD Y10, Y3
	CUBIC(Y7)
	VXORPD Y0, Y0, Y0
	VMAXPD Y0, Y1, Y1
	VMINPD Y12, Y1, Y1
	VCVTTPD2DQY Y1, X1
	VPACKSSDW X1, X1, X1
	VPACKUSWB X1, X1, X1
	VMOVD X1, (DI)(BX*4)
	INCQ BX
	CMPQ BX, n+24(FP)
	JLT b6loop
b6done:
	END
