// The rest of the default scaler, and Pillow's, with AVX2: the same sums
// in the same order as the Go code (see scale_amd64.s).

//go:build amd64 && !purego

#include "textflag.h"

DATA putK<>+0(SB)/8, $65535.0
DATA putK<>+8(SB)/8, $0.5
GLOBL putK<>(SB), RODATA|NOPTR, $16

// func sumsSIMD(acc *[4]float64, rows **[4]float64, contribs *contrib, taps, at, n int)
//
// Four pixels at a time.
TEXT ·sumsSIMD(SB), NOSPLIT, $0-48
	MOVQ acc+0(FP), DI
	MOVQ rows+8(FP), R8
	MOVQ contribs+16(FP), R9
	MOVQ taps+24(FP), R10
	MOVQ at+32(FP), SI
	MOVQ n+40(FP), CX
	SHLQ $5, SI
smloop:
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1
	VXORPD Y2, Y2, Y2
	VXORPD Y3, Y3, Y3
	XORQ DX, DX
	MOVQ R9, R11
smtap:
	MOVQ (R8)(DX*8), AX
	ADDQ SI, AX
	VBROADCASTSD 8(R11), Y8
	VMULPD (AX), Y8, Y4
	VMULPD 32(AX), Y8, Y5
	VMULPD 64(AX), Y8, Y6
	VMULPD 96(AX), Y8, Y7
	VADDPD Y4, Y0, Y0
	VADDPD Y5, Y1, Y1
	VADDPD Y6, Y2, Y2
	VADDPD Y7, Y3, Y3
	ADDQ $16, R11
	INCQ DX
	CMPQ DX, R10
	JNE smtap
	VMOVUPD Y0, (DI)
	VMOVUPD Y1, 32(DI)
	VMOVUPD Y2, 64(DI)
	VMOVUPD Y3, 96(DI)
	ADDQ $128, DI
	ADDQ $128, SI
	SUBQ $4, CX
	JNZ smloop
	VZEROUPPER
	RET

// func putSIMD(dst *byte, acc *[4]float64, n int, inv float64)
//
// Four pixels at a time: no colour above the alpha, times inv, as ftou
// makes 16-bit levels of them, the high bytes.
TEXT ·putSIMD(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ acc+8(FP), SI
	MOVQ n+16(FP), CX
	VBROADCASTSD inv+24(FP), Y15
	VBROADCASTSD putK<>+0(SB), Y14
	VBROADCASTSD putK<>+8(SB), Y13
ptloop:
#define LEVELS(off, X, Y) \
	VMOVUPD off(SI), Y \
	VPERMPD $0xff, Y, Y8 \
	VMINPD Y8, Y, Y \
	VMULPD Y15, Y, Y \
	VMULPD Y14, Y, Y \
	VADDPD Y13, Y, Y \
	VCVTTPD2DQY Y, X
	LEVELS(0, X0, Y0)
	LEVELS(32, X1, Y1)
	LEVELS(64, X2, Y2)
	LEVELS(96, X3, Y3)
	VPACKUSDW X1, X0, X0
	VPACKUSDW X3, X2, X2
	VPSRLW $8, X0, X0
	VPSRLW $8, X2, X2
	VPACKUSWB X2, X0, X0
	VMOVDQU X0, (DI)
	ADDQ $128, SI
	ADDQ $16, DI
	SUBQ $4, CX
	JNZ ptloop
	VZEROUPPER
	RET

DATA pairs<>+0(SB)/8, $0
DATA pairs<>+8(SB)/8, $0
DATA pairs<>+16(SB)/8, $0x0000000100000001
DATA pairs<>+24(SB)/8, $0x0000000100000001
GLOBL pairs<>(SB), RODATA|NOPTR, $32

// CLIP is clip8 of the four sums in X, put at m.
#define CLIP(X, m) \
	VPSRAD $22, X, X \
	VPACKSSDW X, X, X \
	VPACKUSWB X, X, X \
	VMOVD X, m

// func pillowAcrossSIMD(dst, src *byte, first, count, k *int32, ksize, n int)
//
// A pixel at a time, two of its taps at a time.
TEXT ·pillowAcrossSIMD(SB), NOSPLIT, $0-56
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ first+16(FP), R8
	MOVQ count+24(FP), R9
	MOVQ k+32(FP), R10
	MOVQ ksize+40(FP), R11
	MOVQ n+48(FP), CX
	SHLQ $2, R11
	MOVL $0x200000, AX
	VMOVD AX, X15
	VPBROADCASTD X15, X15
	VMOVDQU pairs<>(SB), Y14
paloop:
	MOVLQSX (R8), AX
	LEAQ (SI)(AX*4), AX
	MOVLQSX (R9), DX
	MOVQ R10, BX
	VMOVDQA X15, X0 // and the high half 0
	VPXOR Y3, Y3, Y3
	SUBQ $4, DX
	JLT patwo
pafour:
	VPMOVZXBD (AX), Y1
	VPBROADCASTQ (BX), Y2
	VPERMD Y2, Y14, Y2
	VPMULLD Y2, Y1, Y1
	VPADDD Y1, Y0, Y0
	VPMOVZXBD 8(AX), Y1
	VPBROADCASTQ 8(BX), Y2
	VPERMD Y2, Y14, Y2
	VPMULLD Y2, Y1, Y1
	VPADDD Y1, Y3, Y3
	ADDQ $16, AX
	ADDQ $16, BX
	SUBQ $4, DX
	JGE pafour
patwo:
	ADDQ $2, DX
	JLT paone
	VPMOVZXBD (AX), Y1
	VPBROADCASTQ (BX), Y2
	VPERMD Y2, Y14, Y2
	VPMULLD Y2, Y1, Y1
	VPADDD Y1, Y0, Y0
	ADDQ $8, AX
	ADDQ $8, BX
	SUBQ $2, DX
paone:
	ADDQ $2, DX
	JLE pasum
	VPMOVZXBD (AX), X1
	VPBROADCASTD (BX), X2
	VPMULLD X2, X1, X1
	VPADDD Y1, Y3, Y3
pasum:
	VPADDD Y3, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPADDD X1, X0, X0
	CLIP(X0, (DI))
	ADDQ $4, DI
	ADDQ $4, R8
	ADDQ $4, R9
	ADDQ R11, R10
	DECQ CX
	JNZ paloop
	VZEROUPPER
	RET

// func pillowDownSIMD(dst *byte, rows **byte, k *int32, taps, n int)
//
// Sixteen bytes at a time.
TEXT ·pillowDownSIMD(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ rows+8(FP), R8
	MOVQ k+16(FP), R9
	MOVQ taps+24(FP), R10
	MOVQ n+32(FP), CX
	MOVL $0x200000, AX
	VMOVD AX, X15
	VPBROADCASTD X15, Y15
	XORQ BX, BX
pdloop:
	VMOVDQA Y15, Y0
	VMOVDQA Y15, Y1
	XORQ DX, DX
pdtap:
	MOVQ (R8)(DX*8), AX
	VPBROADCASTD (R9)(DX*4), Y4
	VPMOVZXBD (AX)(BX*1), Y2
	VPMOVZXBD 8(AX)(BX*1), Y3
	VPMULLD Y4, Y2, Y2
	VPMULLD Y4, Y3, Y3
	VPADDD Y2, Y0, Y0
	VPADDD Y3, Y1, Y1
	INCQ DX
	CMPQ DX, R10
	JNE pdtap
	VPSRAD $22, Y0, Y0
	VPSRAD $22, Y1, Y1
	VPACKSSDW Y1, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSWB X1, X0, X0
	VMOVDQU X0, (DI)(BX*1)
	ADDQ $16, BX
	SUBQ $16, CX
	JNZ pdloop
	VZEROUPPER
	RET

// func linearSIMD(row *[4]float64, n int, decode *float32) (done int)
//
// A pixel at a time, as linTable.row has the opaque ones.
TEXT ·linearSIMD(SB), NOSPLIT, $0-32
	MOVQ row+0(FP), DI
	MOVQ n+8(FP), CX
	MOVQ decode+16(FP), R8
	VBROADCASTSD putK<>+0(SB), Y14
	VBROADCASTSD putK<>+8(SB), Y13
	VXORPD Y12, Y12, Y12
	XORQ BX, BX
lnloop:
	VMOVUPD (DI), Y0
	VMOVSD 24(DI), X1
	VUCOMISD X14, X1
	JCS lndone
	VADDPD Y13, Y0, Y2
	VMAXPD Y12, Y2, Y2
	VMINPD Y14, Y2, Y2
	VCVTTPD2DQY Y2, X2
	VMOVQ X2, AX
	VPEXTRD $2, X2, DX
	MOVL AX, R9
	SHRQ $32, AX
	VMOVSS (R8)(R9*4), X3
	VINSERTPS $0x10, (R8)(AX*4), X3, X3
	VINSERTPS $0x20, (R8)(DX*4), X3, X3
	VCVTPS2PD X3, Y3
	VBLENDPD $8, Y0, Y3, Y3
	VMOVUPD Y3, (DI)
	ADDQ $32, DI
	INCQ BX
	CMPQ BX, CX
	JLT lnloop
lndone:
	MOVQ BX, done+24(FP)
	VZEROUPPER
	RET

DATA by255K<>+0(SB)/4, $0x10101
DATA by255K<>+4(SB)/4, $0x100
GLOBL by255K<>(SB), RODATA|NOPTR, $8

DATA alphaK<>+0(SB)/8, $0
DATA alphaK<>+8(SB)/8, $0x000000ff00000000
DATA alphaK<>+16(SB)/8, $0
DATA alphaK<>+24(SB)/8, $0x000000ff00000000
GLOBL alphaK<>(SB), RODATA|NOPTR, $32

// func nrgbaRowSIMD(out *[4]float64, pix *byte, n int)
//
// A colour p of alpha a is p*a*257/255 rounded down, which is p*a plus
// 2*p*a/255 rounded down, for which p*a*0x10101+0x100, within 32 bits, is
// shifted down by 23 (0x10101 is 2^24/255, a little less); the alpha a*257, the same of a colour of 255.
TEXT ·nrgbaRowSIMD(SB), NOSPLIT, $0-24
	MOVQ out+0(FP), DI
	MOVQ pix+8(FP), SI
	MOVQ n+16(FP), CX
	VMOVDQU alphaK<>(SB), Y15
	VPBROADCASTD by255K<>(SB), Y14
	VPBROADCASTD by255K<>+4(SB), Y13
nloop:
	VPMOVZXBD (SI), Y0
	VPMOVZXBD 8(SI), Y1
	VPSHUFD $0xff, Y0, Y2
	VPSHUFD $0xff, Y1, Y3
	VPOR Y15, Y0, Y0
	VPOR Y15, Y1, Y1
	VPMULLW Y2, Y0, Y0
	VPMULLW Y3, Y1, Y1
	VPMULLD Y14, Y0, Y2
	VPMULLD Y14, Y1, Y3
	VPADDD Y13, Y2, Y2
	VPADDD Y13, Y3, Y3
	VPSRLD $23, Y2, Y2
	VPSRLD $23, Y3, Y3
	VPADDD Y2, Y0, Y0
	VPADDD Y3, Y1, Y1
	VCVTDQ2PD X0, Y4
	VEXTRACTI128 $1, Y0, X0
	VCVTDQ2PD X0, Y5
	VCVTDQ2PD X1, Y6
	VEXTRACTI128 $1, Y1, X1
	VCVTDQ2PD X1, Y7
	VMOVUPD Y4, (DI)
	VMOVUPD Y5, 32(DI)
	VMOVUPD Y6, 64(DI)
	VMOVUPD Y7, 96(DI)
	ADDQ $16, SI
	ADDQ $128, DI
	SUBQ $4, CX
	JNZ nloop
	VZEROUPPER
	RET
