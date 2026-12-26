//go:build !purego

#include "textflag.h"

// The predictors of eight pixels: SI is at them, DX at those above, and the
// prediction goes to Y0. Y15 has ones in every byte, Y14 is zero, Y13 has a
// 1 in every 16 bits.

// AVG leaves in OUT the average of A and B rounded down: VPAVGB rounds up,
// which is one more where the sum is odd.
#define AVG(A, B, OUT, TMP) \
	VPXOR A, B, TMP; \
	VPAVGB A, B, OUT; \
	VPAND Y15, TMP, TMP; \
	VPSUBB TMP, OUT, OUT

#define NEXT \
	VMOVDQU (SI), Y12; \
	VPSUBB Y0, Y12, Y12; \
	VMOVDQU Y12, (DI); \
	ADDQ $32, SI; \
	ADDQ $32, DX; \
	ADDQ $32, DI; \
	SUBQ $8, CX

// SAD leaves in OUT the sum of the absolute channel differences of each
// pixel of A and B.
#define SAD(A, B, OUT, TMP) \
	VPSUBUSB A, B, TMP; \
	VPSUBUSB B, A, OUT; \
	VPOR TMP, OUT, OUT; \
	VPMADDUBSW Y15, OUT, OUT; \
	VPMADDWD Y13, OUT, OUT

// func residualsSIMD(mode int, cur, up *uint32, n int, out *uint32)
TEXT ·residualsSIMD(SB), NOSPLIT, $0-40
	MOVQ mode+0(FP), AX
	MOVQ cur+8(FP), SI
	MOVQ up+16(FP), DX
	MOVQ n+24(FP), CX
	MOVQ out+32(FP), DI
	VPXOR Y14, Y14, Y14
	VPCMPEQB Y13, Y13, Y13
	VPSUBB Y13, Y14, Y15 // 1 in every byte
	VPSRLW $15, Y13, Y13 // 1 in every word
	CMPQ AX, $7
	JGE high
	CMPQ AX, $3
	JGE mid
	CMPQ AX, $1
	JEQ m1
	JGT m2
	VPCMPEQD Y0, Y0, Y0
	VPSLLD $24, Y0, Y0
m0:
	NEXT
	JNZ m0
	JMP done
m1:
	VMOVDQU -4(SI), Y0
	NEXT
	JNZ m1
	JMP done
m2:
	VMOVDQU (DX), Y0
	NEXT
	JNZ m2
	JMP done
mid:
	CMPQ AX, $4
	JEQ m4
	JGT m56
m3:
	VMOVDQU 4(DX), Y0
	NEXT
	JNZ m3
	JMP done
m4:
	VMOVDQU -4(DX), Y0
	NEXT
	JNZ m4
	JMP done
m56:
	CMPQ AX, $6
	JEQ m6
m5:
	VMOVDQU -4(SI), Y1
	VMOVDQU 4(DX), Y2
	AVG(Y1, Y2, Y3, Y4)
	VMOVDQU (DX), Y2
	AVG(Y3, Y2, Y0, Y4)
	NEXT
	JNZ m5
	JMP done
m6:
	VMOVDQU -4(SI), Y1
	VMOVDQU -4(DX), Y2
	AVG(Y1, Y2, Y0, Y4)
	NEXT
	JNZ m6
	JMP done
high:
	CMPQ AX, $10
	JEQ m10
	JGT higher
	CMPQ AX, $8
	JEQ m8
	JGT m9
m7:
	VMOVDQU -4(SI), Y1
	VMOVDQU (DX), Y2
	AVG(Y1, Y2, Y0, Y4)
	NEXT
	JNZ m7
	JMP done
m8:
	VMOVDQU -4(DX), Y1
	VMOVDQU (DX), Y2
	AVG(Y1, Y2, Y0, Y4)
	NEXT
	JNZ m8
	JMP done
m9:
	VMOVDQU (DX), Y1
	VMOVDQU 4(DX), Y2
	AVG(Y1, Y2, Y0, Y4)
	NEXT
	JNZ m9
	JMP done
m10:
	VMOVDQU -4(SI), Y1
	VMOVDQU -4(DX), Y2
	AVG(Y1, Y2, Y3, Y4)
	VMOVDQU (DX), Y1
	VMOVDQU 4(DX), Y2
	AVG(Y1, Y2, Y5, Y4)
	AVG(Y3, Y5, Y0, Y4)
	NEXT
	JNZ m10
	JMP done
higher:
	CMPQ AX, $12
	JEQ m12
	JGT m13
m11:
	// The left one where the one above and to the left is nearer to that
	// above than to it.
	VMOVDQU -4(SI), Y1
	VMOVDQU (DX), Y2
	VMOVDQU -4(DX), Y3
	SAD(Y3, Y2, Y4, Y6)
	SAD(Y3, Y1, Y5, Y6)
	VPCMPGTD Y4, Y5, Y5
	VPBLENDVB Y5, Y1, Y2, Y0
	NEXT
	JNZ m11
	JMP done
m12:
	VMOVDQU -4(SI), Y1
	VMOVDQU (DX), Y2
	VMOVDQU -4(DX), Y3
	VPUNPCKLBW Y14, Y1, Y4
	VPUNPCKLBW Y14, Y2, Y5
	VPADDW Y5, Y4, Y4
	VPUNPCKLBW Y14, Y3, Y5
	VPSUBW Y5, Y4, Y4
	VPUNPCKHBW Y14, Y1, Y6
	VPUNPCKHBW Y14, Y2, Y7
	VPADDW Y7, Y6, Y6
	VPUNPCKHBW Y14, Y3, Y7
	VPSUBW Y7, Y6, Y6
	VPACKUSWB Y6, Y4, Y0
	NEXT
	JNZ m12
	JMP done
m13:
	VMOVDQU -4(SI), Y1
	VMOVDQU (DX), Y2
	VMOVDQU -4(DX), Y3
	AVG(Y1, Y2, Y5, Y4)
	VPUNPCKLBW Y14, Y5, Y6 // a
	VPUNPCKLBW Y14, Y3, Y7 // b
	VPSUBW Y7, Y6, Y7
	VPSRLW $15, Y7, Y8 // towards zero
	VPADDW Y8, Y7, Y7
	VPSRAW $1, Y7, Y7
	VPADDW Y7, Y6, Y6
	VPUNPCKHBW Y14, Y5, Y9
	VPUNPCKHBW Y14, Y3, Y10
	VPSUBW Y10, Y9, Y10
	VPSRLW $15, Y10, Y8
	VPADDW Y8, Y10, Y10
	VPSRAW $1, Y10, Y10
	VPADDW Y10, Y9, Y9
	VPACKUSWB Y9, Y6, Y0
	NEXT
	JNZ m13
done:
	VZEROUPPER
	RET

// func matchSIMD(a, b *uint32, n int) int
TEXT ·matchSIMD(SB), NOSPLIT, $0-32
	MOVQ a+0(FP), SI
	MOVQ b+8(FP), DI
	MOVQ n+16(FP), CX
	XORQ BX, BX
eight:
	VMOVDQU (SI)(BX*4), Y0
	VPCMPEQD (DI)(BX*4), Y0, Y0
	VMOVMSKPS Y0, AX
	XORL $0xff, AX
	JNZ differ
	ADDQ $8, BX
	CMPQ BX, CX
	JLT eight
	JMP end
differ:
	BSFL AX, AX
	ADDQ AX, BX
end:
	MOVQ BX, ret+24(FP)
	VZEROUPPER
	RET

// func boxSIMD(p *uint32, off *[16]int32) uint32
TEXT ·boxSIMD(SB), NOSPLIT, $0-20
	MOVQ p+0(FP), SI
	MOVQ off+8(FP), DI
	VPBROADCASTD (SI), Y0
	VMOVDQU (DI), Y1
	VMOVDQU 32(DI), Y2
	VPCMPEQD Y3, Y3, Y3
	VPCMPEQD Y4, Y4, Y4
	VPXOR Y5, Y5, Y5
	VPXOR Y6, Y6, Y6
	VPGATHERDD Y3, (SI)(Y1*4), Y5
	VPGATHERDD Y4, (SI)(Y2*4), Y6
	VPCMPEQD Y0, Y5, Y5
	VPCMPEQD Y0, Y6, Y6
	VMOVMSKPS Y5, AX
	VMOVMSKPS Y6, BX
	SHLL $8, BX
	ORL BX, AX
	MOVL AX, ret+16(FP)
	VZEROUPPER
	RET
