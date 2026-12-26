// The passes of the default scaler (resize.go's feed) with AVX2: the four
// channels of a pixel in the lanes of one register, each multiplied and
// then added (never fused) in the order of the Go code, so every sum is
// the same to the bit.

//go:build amd64 && !purego

#include "textflag.h"

DATA scOne<>+0(SB)/8, $0x3ff0000000000000
GLOBL scOne<>(SB), RODATA|NOPTR, $8

// func hpassSIMD(tmp, row *[4]float64, s0 int, sources *source, contribs *contrib, n int, ca bool)
TEXT ·hpassSIMD(SB), NOSPLIT, $0-49
	MOVQ tmp+0(FP), DI
	MOVQ row+8(FP), SI
	MOVQ s0+16(FP), AX
	SHLQ $5, AX
	SUBQ AX, SI
	MOVQ sources+24(FP), R8
	MOVQ contribs+32(FP), R9
	MOVQ n+40(FP), CX
	MOVBQZX ca+48(FP), DX
	VBROADCASTSD scOne<>(SB), Y15
	TESTQ CX, CX
	JLE hdone
	// Two pixels at a time, the sums side by side: an addition has to wait
	// for the one before it in the same sum.
	SUBQ $2, CX
	JLT hlast
hpair:
	MOVLQSX 0(R8), R10
	MOVLQSX 4(R8), R11
	MOVLQSX 24(R8), R12
	MOVLQSX 28(R8), R14
	SUBQ R10, R11 // taps of the first
	SUBQ R12, R14 // of the second
	SHLQ $4, R10
	SHLQ $4, R12
	ADDQ R9, R10
	ADDQ R9, R12
	VXORPD Y0, Y0, Y0
	VXORPD Y3, Y3, Y3
	MOVQ R11, BX
	CMPQ R14, BX
	CMOVQLT R14, BX // of both
	SUBQ BX, R11
	SUBQ BX, R14
	TESTQ BX, BX
	JLE hrest1
hboth:
	MOVLQSX 0(R10), R13
	MOVLQSX 0(R12), AX
	SHLQ $5, R13
	SHLQ $5, AX
	VBROADCASTSD 8(R10), Y1
	VBROADCASTSD 8(R12), Y4
	VMULPD (SI)(R13*1), Y1, Y2
	VMULPD (SI)(AX*1), Y4, Y5
	VADDPD Y2, Y0, Y0
	VADDPD Y5, Y3, Y3
	ADDQ $16, R10
	ADDQ $16, R12
	DECQ BX
	JNZ hboth
hrest1:
	TESTQ R11, R11
	JLE hrest2
	MOVLQSX 0(R10), R13
	SHLQ $5, R13
	VBROADCASTSD 8(R10), Y1
	VMULPD (SI)(R13*1), Y1, Y2
	VADDPD Y2, Y0, Y0
	ADDQ $16, R10
	DECQ R11
	JMP hrest1
hrest2:
	TESTQ R14, R14
	JLE hput2
	MOVLQSX 0(R12), R13
	SHLQ $5, R13
	VBROADCASTSD 8(R12), Y1
	VMULPD (SI)(R13*1), Y1, Y2
	VADDPD Y2, Y3, Y3
	ADDQ $16, R12
	DECQ R14
	JMP hrest2
hput2:
	VBROADCASTSD 16(R8), Y1
	VBROADCASTSD 40(R8), Y4
	VMULPD Y1, Y0, Y0
	VMULPD Y4, Y3, Y3
	TESTQ DX, DX
	JZ hstore2
	VBLENDPD $8, Y15, Y0, Y0
	VBLENDPD $8, Y15, Y3, Y3
hstore2:
	VMOVUPD Y0, (DI)
	VMOVUPD Y3, 32(DI)
	ADDQ $64, DI
	ADDQ $48, R8
	SUBQ $2, CX
	JGE hpair
hlast:
	ADDQ $2, CX
	JLE hdone
hloop:
	MOVLQSX 0(R8), R10
	MOVLQSX 4(R8), R11
	VXORPD Y0, Y0, Y0
	CMPQ R10, R11
	JGE hsum
	MOVQ R10, R12
	SHLQ $4, R12
	ADDQ R9, R12
htap:
	MOVLQSX 0(R12), R13
	SHLQ $5, R13
	VBROADCASTSD 8(R12), Y1
	VMULPD (SI)(R13*1), Y1, Y2
	VADDPD Y2, Y0, Y0
	ADDQ $16, R12
	INCQ R10
	CMPQ R10, R11
	JLT htap
hsum:
	VBROADCASTSD 16(R8), Y1
	VMULPD Y1, Y0, Y0
	TESTQ DX, DX
	JZ hstore
	VBLENDPD $8, Y15, Y0, Y0
hstore:
	VMOVUPD Y0, (DI)
	ADDQ $32, DI
	ADDQ $24, R8
	DECQ CX
	JNZ hloop
hdone:
	VZEROUPPER
	RET

// func vpassSIMD(acc, tmp *[4]float64, n int, w float64)
TEXT ·vpassSIMD(SB), NOSPLIT, $0-32
	MOVQ acc+0(FP), DI
	MOVQ tmp+8(FP), SI
	MOVQ n+16(FP), CX
	VBROADCASTSD w+24(FP), Y1
	CMPQ CX, $2
	JLT vone
vtwo:
	VMULPD (SI), Y1, Y2
	VMULPD 32(SI), Y1, Y3
	VADDPD (DI), Y2, Y2
	VADDPD 32(DI), Y3, Y3
	VMOVUPD Y2, (DI)
	VMOVUPD Y3, 32(DI)
	ADDQ $64, SI
	ADDQ $64, DI
	SUBQ $2, CX
	CMPQ CX, $2
	JGE vtwo
vone:
	TESTQ CX, CX
	JLE vdone
	VMULPD (SI), Y1, Y2
	VADDPD (DI), Y2, Y2
	VMOVUPD Y2, (DI)
vdone:
	VZEROUPPER
	RET

// func vpassGraySIMD(acc, tmp *float64, n int, w float64)
TEXT ·vpassGraySIMD(SB), NOSPLIT, $0-32
	MOVQ acc+0(FP), DI
	MOVQ tmp+8(FP), SI
	MOVQ n+16(FP), CX
	VBROADCASTSD w+24(FP), Y1
	CMPQ CX, $4
	JLT gtail
gfour:
	VMULPD (SI), Y1, Y2
	VADDPD (DI), Y2, Y2
	VMOVUPD Y2, (DI)
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $4, CX
	CMPQ CX, $4
	JGE gfour
gtail:
	TESTQ CX, CX
	JLE gdone
	VMULSD (SI), X1, X2
	VADDSD (DI), X2, X2
	VMOVSD X2, (DI)
	ADDQ $8, SI
	ADDQ $8, DI
	DECQ CX
	JMP gtail
gdone:
	VZEROUPPER
	RET

// func rgbaRowSIMD(out *[4]float64, pix *byte, n int)
TEXT ·rgbaRowSIMD(SB), NOSPLIT, $0-24
	MOVQ out+0(FP), DI
	MOVQ pix+8(FP), SI
	MOVQ n+16(FP), CX
	CMPQ CX, $2
	JLT rone
rtwo:
	VPMOVZXBD (SI), Y0
	VPSLLD $8, Y0, Y1
	VPOR Y1, Y0, Y0
	VCVTDQ2PD X0, Y2
	VEXTRACTI128 $1, Y0, X3
	VCVTDQ2PD X3, Y3
	VMOVUPD Y2, (DI)
	VMOVUPD Y3, 32(DI)
	ADDQ $8, SI
	ADDQ $64, DI
	SUBQ $2, CX
	CMPQ CX, $2
	JGE rtwo
rone:
	TESTQ CX, CX
	JLE rdone
	VPMOVZXBD (SI), X0
	VPSLLD $8, X0, X1
	VPOR X1, X0, X0
	VCVTDQ2PD X0, Y2
	VMOVUPD Y2, (DI)
rdone:
	VZEROUPPER
	RET
