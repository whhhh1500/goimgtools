//go:build !purego

#include "textflag.h"

DATA down<>+0(SB)/8, $0x191a1b1c1d1e1f20
DATA down<>+8(SB)/8, $0x1112131415161718
DATA down<>+16(SB)/8, $0x090a0b0c0d0e0f10
DATA down<>+24(SB)/8, $0x0102030405060708
GLOBL down<>(SB), RODATA|NOPTR, $32

// func sumsSIMD(a, b uint32, p *byte, n int) (a1, b1 uint32)
TEXT ·sumsSIMD(SB), NOSPLIT, $0-32
	MOVL a+0(FP), AX
	MOVL b+4(FP), BX
	MOVQ p+8(FP), SI
	MOVQ n+16(FP), CX
	VMOVD AX, X0 // the first sum, in parts
	VMOVD BX, X1 // the second, but for 32 times the first before each step
	VPXOR X2, X2, X2 // the firsts before each step, added
	VPXOR X7, X7, X7
	VMOVDQU down<>(SB), Y6
	VPCMPEQW Y5, Y5, Y5
	VPSRLW $15, Y5, Y5
step:
	VMOVDQU (SI), Y3
	VPADDD Y0, Y2, Y2
	VPSADBW Y7, Y3, Y4
	VPADDD Y4, Y0, Y0
	VPMADDUBSW Y6, Y3, Y3
	VPMADDWD Y5, Y3, Y3
	VPADDD Y3, Y1, Y1
	ADDQ $32, SI
	SUBQ $32, CX
	JNZ step
	VPSLLD $5, Y2, Y2
	VPADDD Y2, Y1, Y1
	VEXTRACTI128 $1, Y0, X2
	VPADDD X2, X0, X0
	VPSHUFD $0x4e, X0, X2
	VPADDD X2, X0, X0
	VMOVD X0, AX
	VEXTRACTI128 $1, Y1, X2
	VPADDD X2, X1, X1
	VPSHUFD $0x4e, X1, X2
	VPADDD X2, X1, X1
	VPSHUFD $0xb1, X1, X2
	VPADDD X2, X1, X1
	VMOVD X1, BX
	VZEROUPPER
	MOVL AX, a1+24(FP)
	MOVL BX, b1+28(FP)
	RET
