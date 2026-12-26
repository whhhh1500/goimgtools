//go:build amd64 && !purego

#include "textflag.h"

// func upSIMD(cur, up *byte, n int)
TEXT ·upSIMD(SB), NOSPLIT, $0-24
	MOVQ cur+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ n+16(FP), CX
upstep:
	VMOVDQU (DI), Y0
	VPADDB (SI), Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $32, DI
	ADDQ $32, SI
	SUBQ $32, CX
	JNZ upstep
	VZEROUPPER
	RET

// func avgSIMD(cur, up *byte, bpp, n int)
//
// The average rounded down is the one rounded up less the lowest bit of
// the exclusive or.
TEXT ·avgSIMD(SB), NOSPLIT, $0-32
	MOVQ cur+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ bpp+16(FP), DX
	MOVQ n+24(FP), CX
	VPCMPEQB X7, X7, X7
	VPABSB X7, X7 // ones
	MOVQ DI, AX
	SUBQ DX, AX
	VMOVD (AX), X0 // the pixel to the left
	VMOVD (DI), X1 // as stored
avgstep:
	VMOVD (SI), X2
	VPXOR X2, X0, X3
	VPAVGB X2, X0, X4
	VPAND X7, X3, X3
	VPSUBB X3, X4, X4
	VPADDB X4, X1, X0
	VMOVD (DI)(DX*1), X1
	VMOVD X0, (DI)
	ADDQ DX, DI
	ADDQ DX, SI
	DECQ CX
	JNZ avgstep
	VMOVD X1, (DI)
	RET

// func paethSIMD(cur, up *byte, bpp, n int)
//
// In words: a the pixel to the left, b above, c above that to the left. Of
// |b-c|, |a-c| and |a+b-2c| the first that is the least tells a, b or c.
TEXT ·paethSIMD(SB), NOSPLIT, $0-32
	MOVQ cur+0(FP), DI
	MOVQ up+8(FP), SI
	MOVQ bpp+16(FP), DX
	MOVQ n+24(FP), CX
	MOVQ DI, AX
	SUBQ DX, AX
	VPMOVZXBW (AX), X0 // a
	MOVQ SI, AX
	SUBQ DX, AX
	VPMOVZXBW (AX), X2 // c
	VPMOVZXBW (DI), X3 // as stored
paethstep:
	VPMOVZXBW (SI), X1 // b
	VPSUBW X2, X1, X4 // b-c
	VPSUBW X2, X0, X5 // a-c
	VPADDW X4, X5, X6
	VPABSW X4, X4
	VPABSW X5, X5
	VPABSW X6, X6
	VPMINSW X5, X4, X7
	VPMINSW X6, X7, X7
	VPCMPEQW X7, X5, X5
	VPCMPEQW X7, X4, X4
	VPBLENDVB X5, X1, X2, X6 // b where it is nearest, else c
	VPBLENDVB X4, X0, X6, X6 // a where it is nearest
	VPADDB X6, X3, X0
	VPACKUSWB X0, X0, X6
	VPMOVZXBW (DI)(DX*1), X3
	VMOVD X6, (DI)
	VMOVDQA X1, X2
	ADDQ DX, DI
	ADDQ DX, SI
	DECQ CX
	JNZ paethstep
	VPACKUSWB X3, X3, X3
	VMOVD X3, (DI)
	RET
