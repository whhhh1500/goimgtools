// The mapping to a palette and the statistics it is chosen from with AVX2:
// whole numbers throughout, the same as the Go code's.

//go:build amd64 && !purego

#include "go_asm.h"
#include "textflag.h"

// Four numbers a coordinate each, as they lie in a point.
#define FOUR(name, a, b, c, d) \
	DATA name<>+0(SB)/4, $a \
	DATA name<>+4(SB)/4, $b \
	DATA name<>+8(SB)/4, $c \
	DATA name<>+12(SB)/4, $d \
	GLOBL name<>(SB), RODATA|NOPTR, $16

FOUR(qSolid, 0, 0, 0, 5100) // maxA
FOUR(qMost, 4080, 4080, 4080, 5100) // maxC, maxA
FOUR(qDown, 6, 7, 6, 32) // rbShift, cellShift
FOUR(qSide, 31, 31, 31, 31) // fullSide - 1
FOUR(qUp, 10, 5, 0, 0)
FOUR(qCalm, 6, 6, 6, 6) // calmActivity
FOUR(qTwo, 2, 2, 2, 2) // leastDither
FOUR(qWhole, 16, 16, 16, 16)
FOUR(qLow, 7, 3, 7, 0) // what a bin leaves of red, green and blue

// Where each of eight distances comes from.
DATA qPlace<>+0(SB)/4, $0
DATA qPlace<>+4(SB)/4, $1
DATA qPlace<>+8(SB)/4, $4
DATA qPlace<>+12(SB)/4, $5
DATA qPlace<>+16(SB)/4, $2
DATA qPlace<>+20(SB)/4, $3
DATA qPlace<>+24(SB)/4, $6
DATA qPlace<>+28(SB)/4, $7
GLOBL qPlace<>(SB), RODATA|NOPTR, $32

// COORDS makes X0 the coordinates of the opaque pixel at (R8), from the
// table R14.
#define COORDS \
	MOVBLZX (R8), AX \
	VMOVD (R14)(AX*4), X0 \
	MOVBLZX 1(R8), AX \
	VPINSRD $1, 1024(R14)(AX*4), X0, X0 \
	MOVBLZX 2(R8), AX \
	VPINSRD $2, 2048(R14)(AX*4), X0, X0 \
	VPOR qSolid<>(SB), X0, X0

// CELL makes BX what the slab SI says of the cell of the point X0.
#define CELL \
	VPSRLVD qDown<>(SB), X0, X1 \
	VPMINSD qSide<>(SB), X1, X1 \
	VPSLLVD qUp<>(SB), X1, X1 \
	VPSHUFD $0x4e, X1, X2 \
	VPOR X2, X1, X1 \
	VPSRLQ $32, X1, X2 \
	VPOR X2, X1, X1 \
	VMOVD X1, AX \
	MOVL (SI)(AX*4), BX

// LIST makes BX the start of the list BX stands for, among the chunks DI,
// CX its length and Y1 the point X0 four times over, 16 bits a coordinate.
#define LIST \
	MOVL BX, CX \
	ANDL $511, CX \
	SHRL $9, BX \
	MOVL BX, AX \
	SHRL $16, AX \
	ANDL $0xffff, BX \
	LEAQ (AX)(AX*2), AX \
	ADDQ (DI)(AX*8), BX \
	VPACKSSDW X0, X0, X1 \
	VPBROADCASTQ X1, Y1

// EIGHT finds the nearest of eight entries of the palette DX listed at
// (BX), those past the end of the list among them (they are no nearer):
// AX becomes its place in the list and R13 its squared distance.
#define EIGHT \
	MOVBLZX (BX), AX \
	VMOVQ (DX)(AX*8), X2 \
	MOVBLZX 1(BX), AX \
	VMOVHPS (DX)(AX*8), X2, X2 \
	MOVBLZX 2(BX), AX \
	VMOVQ (DX)(AX*8), X4 \
	MOVBLZX 3(BX), AX \
	VMOVHPS (DX)(AX*8), X4, X4 \
	VINSERTI128 $1, X4, Y2, Y2 \
	MOVBLZX 4(BX), AX \
	VMOVQ (DX)(AX*8), X3 \
	MOVBLZX 5(BX), AX \
	VMOVHPS (DX)(AX*8), X3, X3 \
	MOVBLZX 6(BX), AX \
	VMOVQ (DX)(AX*8), X4 \
	MOVBLZX 7(BX), AX \
	VMOVHPS (DX)(AX*8), X4, X4 \
	VINSERTI128 $1, X4, Y3, Y3 \
	VPSUBW Y1, Y2, Y2 \
	VPSUBW Y1, Y3, Y3 \
	VPMADDWD Y2, Y2, Y2 \
	VPMADDWD Y3, Y3, Y3 \
	VPHADDD Y3, Y2, Y2 \
	VPSLLD $5, Y2, Y2 \
	VPOR qPlace<>(SB), Y2, Y2 \
	VEXTRACTI128 $1, Y2, X3 \
	VPMINUD X3, X2, X2 \
	VPSHUFD $0x4e, X2, X3 \
	VPMINUD X3, X2, X2 \
	VPSHUFD $0xb1, X2, X3 \
	VPMINUD X3, X2, X2 \
	VMOVD X2, R13 \
	MOVL R13, AX \
	ANDL $31, AX \
	SHRL $5, R13

// func ditherSIMD(a *ditherRun) int
TEXT ·ditherSIMD(SB), NOSPLIT, $16-16
	MOVQ a+0(FP), AX
	MOVQ ditherRun_px(AX), R8
	MOVQ ditherRun_dst(AX), R9
	MOVQ ditherRun_act(AX), R10
	MOVQ ditherRun_cur(AX), R11
	MOVQ ditherRun_nxt(AX), R12
	MOVQ ditherRun_slab(AX), SI
	MOVQ ditherRun_chunks(AX), DI
	MOVQ ditherRun_pal(AX), DX
	MOVQ ditherRun_coords(AX), R14
	MOVQ ditherRun_shares(AX), R15
	MOVQ ditherRun_n(AX), CX
	MOVQ CX, left-8(SP)
	VPBROADCASTD ditherRun_limit(AX), X7
	VPXOR X9, X9, X9
	VPSUBD X7, X9, X8
	VMOVD ditherRun_first(AX), X10
	VMOVDQU qMost<>(SB), X11
	VMOVDQU qWhole<>(SB), X12
	MOVQ ditherRun_dir(AX), CX
	MOVQ CX, dir-16(SP)
	SHLQ $4, CX
	VPXOR X13, X13, X13 // the error of the pixel before for this one
	VMOVDQU (R12), X14 // what the next row has of the pixel before
	VMOVDQU (R12)(CX*1), X15 // and of this one
diloop:
	CMPQ left-8(SP), $0
	JEQ didone
	CMPB 3(R8), $255
	JNE didone
	COORDS
	VPADDD (R11), X13, X1
	VPSRAD $31, X1, X2
	VPSRLD $28, X2, X2
	VPADDD X2, X1, X1
	VPSRAD $4, X1, X1
	VPMINSD X7, X1, X1
	VPMAXSD X8, X1, X1
	VPBLENDD $8, X9, X1, X1
	VPADDD X1, X0, X0
	VPMAXSD X9, X0, X0
	VPMINSD X11, X0, X0
	CELL
	TESTL BX, BX
	JEQ didone
	LIST
	EIGHT
	CMPL CX, $8
	JHI dilong
	MOVBLZX (BX)(AX*1), AX
difound:
	VPMOVSXWD (DX)(AX*8), X1
	VMOVD X10, CX
	ADDL CX, AX
	MOVB AX, (R9)
	VPSUBD X1, X0, X0
	CMPL R13, $25600 // bigError squared
	JHI dibig
discale:
	// The share passed on, sixteenths: what the error is over twice the
	// activity, 2 to 16; all of it where it is calm.
	MOVWLZX (R10), AX
	VMOVD (R15)(AX*4), X2
	VMOVD AX, X3
	VPCMPGTD qCalm<>(SB), X3, X3
	VPANDN X12, X3, X3
	VPMAXUD qTwo<>(SB), X3, X3
	VPABSD X0, X4
	VPSHUFD $0x4e, X4, X5
	VPADDD X5, X4, X4
	VPSHUFD $0xb1, X4, X5
	VPADDD X5, X4, X4
	VPMULUDQ X2, X4, X4
	VPSRLQ $32, X4, X4
	VPMAXUD X3, X4, X4
	VPMINUD X12, X4, X4
	VPBROADCASTD X4, X4
	VPMADDWD X4, X0, X0
	VPSRAD $31, X0, X1
	VPSRLD $28, X1, X1
	VPADDD X1, X0, X0
	VPSRAD $4, X0, X0
	VPSLLD $3, X0, X1
	VPSUBD X0, X1, X13
	VPADDD X0, X0, X1
	VPADDD X1, X0, X1
	VPADDD X1, X14, X1
	VMOVDQU X1, (R12)
	VPSLLD $2, X0, X1
	VPADDD X0, X1, X1
	VPADDD X1, X15, X14
	VMOVDQA X0, X15
	MOVQ dir-16(SP), CX
	LEAQ (R8)(CX*4), R8
	ADDQ CX, R9
	LEAQ (R10)(CX*2), R10
	SHLQ $4, CX
	ADDQ CX, R11
	ADDQ CX, R12
	DECQ left-8(SP)
	JMP diloop
dibig:
	// Three quarters of it.
	VPADDD X0, X0, X1
	VPADDD X1, X0, X0
	VPSRAD $31, X0, X1
	VPSRLD $30, X1, X1
	VPADDD X1, X0, X0
	VPSRAD $2, X0, X0
	JMP discale
dilong:
	// More than eight, eight after eight: the best so far in SI (which
	// entry) and R15 (how far).
	MOVBLZX (BX)(AX*1), SI
	MOVL R13, R15
dimore:
	ADDQ $8, BX
	SUBL $8, CX
	EIGHT
	MOVBLZX (BX)(AX*1), AX
	CMPL R13, R15
	CMOVLCS AX, SI
	CMOVLCS R13, R15
	CMPL CX, $8
	JHI dimore
	MOVL SI, AX
	MOVL R15, R13
	MOVQ a+0(FP), CX
	MOVQ ditherRun_slab(CX), SI
	MOVQ ditherRun_shares(CX), R15
	JMP difound
didone:
	MOVQ dir-16(SP), CX
	SHLQ $4, CX
	VMOVDQU X14, (R12)
	VMOVDQU X15, (R12)(CX*1)
	VPADDD (R11), X13, X13
	VMOVDQU X13, (R11)
	MOVQ a+0(FP), AX
	MOVQ ditherRun_n(AX), AX
	SUBQ left-8(SP), AX
	MOVQ AX, ret+8(FP)
	VZEROUPPER
	RET

// func assignSIMD(a *assignRun) int
TEXT ·assignSIMD(SB), NOSPLIT, $0-16
	MOVQ a+0(FP), AX
	MOVQ assignRun_px(AX), R8
	MOVQ assignRun_wt(AX), R9
	MOVQ assignRun_n(AX), R10
	MOVQ assignRun_slab(AX), SI
	MOVQ assignRun_chunks(AX), DI
	MOVQ assignRun_pal(AX), DX
	MOVQ assignRun_coords(AX), R14
	MOVQ assignRun_count(AX), R11
	MOVQ assignRun_sum(AX), R12
asloop:
	TESTQ R10, R10
	JEQ asdone
	CMPB 3(R8), $255
	JNE asdone
	COORDS
	CELL
	TESTL BX, BX
	JEQ asdone
	LIST
	EIGHT
	CMPL CX, $8
	JHI aslong
	MOVBLZX (BX)(AX*1), AX
asfound:
	MOVBLZX (R9), CX
	ADDQ CX, (R11)(AX*8)
	VMOVD CX, X1
	VPBROADCASTD X1, X1
	VPMADDWD X1, X0, X0
	VPMOVZXDQ X0, Y0
	SHLQ $5, AX
	VPADDQ (R12)(AX*1), Y0, Y0
	VMOVDQU Y0, (R12)(AX*1)
	ADDQ $4, R8
	INCQ R9
	DECQ R10
	JMP asloop
aslong:
	MOVBLZX (BX)(AX*1), SI
	MOVL R13, R15
asmore:
	ADDQ $8, BX
	SUBL $8, CX
	EIGHT
	MOVBLZX (BX)(AX*1), AX
	CMPL R13, R15
	CMOVLCS AX, SI
	CMOVLCS R13, R15
	CMPL CX, $8
	JHI asmore
	MOVL SI, AX
	MOVQ a+0(FP), CX
	MOVQ assignRun_slab(CX), SI
	JMP asfound
asdone:
	MOVQ a+0(FP), AX
	MOVQ assignRun_n(AX), AX
	SUBQ R10, AX
	MOVQ AX, ret+8(FP)
	VZEROUPPER
	RET

// func nearestSIMD(pal, t *[4]int16, n int, d *[256]int32) int
TEXT ·nearestSIMD(SB), NOSPLIT, $0-40
	MOVQ pal+0(FP), SI
	MOVQ t+8(FP), AX
	MOVQ n+16(FP), CX
	MOVQ d+24(FP), DI
	VPBROADCASTQ (AX), Y15
	VPCMPEQD Y14, Y14, Y14
	VPSRLD $1, Y14, Y14
	XORQ BX, BX
neloop:
	VPSUBW (SI), Y15, Y0
	VPSUBW 32(SI), Y15, Y1
	VPMADDWD Y0, Y0, Y0
	VPMADDWD Y1, Y1, Y1
	VPHADDD Y1, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VPMINSD Y0, Y14, Y14
	VMOVDQU Y0, (DI)(BX*4)
	ADDQ $64, SI
	ADDQ $8, BX
	CMPQ BX, CX
	JLT neloop
	VEXTRACTI128 $1, Y14, X0
	VPMINSD X0, X14, X14
	VPSHUFD $0x4e, X14, X0
	VPMINSD X0, X14, X14
	VPSHUFD $0xb1, X14, X0
	VPMINSD X0, X14, X14
	VPBROADCASTD X14, Y14
	XORQ BX, BX
nefind:
	VPCMPEQD (DI)(BX*4), Y14, Y0
	VMOVMSKPS Y0, AX
	ADDQ $8, BX
	TESTL AX, AX
	JEQ nefind
	BSFL AX, AX
	LEAQ -8(BX)(AX*1), AX
	MOVQ AX, ret+32(FP)
	VZEROUPPER
	RET
// BUSY makes D the second differences of four pixels, along the row and
// across, without their signs, added up two channels at a time.
#define BUSY(off, D) \
	VPMOVZXBW off(SI)(BX*4), D \
	VPADDW D, D, D \
	VPMOVZXBW off-4(SI)(BX*4), Y2 \
	VPMOVZXBW off+4(SI)(BX*4), Y3 \
	VPSUBW Y2, D, Y4 \
	VPSUBW Y3, Y4, Y4 \
	VPMOVZXBW off(R8)(BX*4), Y2 \
	VPMOVZXBW off(R9)(BX*4), Y3 \
	VPSUBW Y2, D, D \
	VPSUBW Y3, D, D \
	VPABSW Y4, Y4 \
	VPABSW D, D \
	VPADDW Y4, D, D \
	VPMADDWD Y15, D, D

// func activitySIMD(act *uint16, prev, cur, next *byte, n int)
TEXT ·activitySIMD(SB), NOSPLIT, $0-40
	MOVQ act+0(FP), DI
	MOVQ prev+8(FP), R8
	MOVQ cur+16(FP), SI
	MOVQ next+24(FP), R9
	MOVQ n+32(FP), CX
	VPCMPEQD Y15, Y15, Y15
	VPSRLW $15, Y15, Y15
	XORQ BX, BX
acloop:
	BUSY(0, Y0)
	BUSY(16, Y1)
	VPHADDD Y1, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSDW X1, X0, X0
	VMOVDQU X0, (DI)(BX*2)
	ADDQ $8, BX
	CMPQ BX, CX
	JLT acloop
	VZEROUPPER
	RET

// ALONG is BUSY along the row only.
#define ALONG(off, D) \
	VPMOVZXBW off(SI)(BX*4), D \
	VPADDW D, D, D \
	VPMOVZXBW off-4(SI)(BX*4), Y2 \
	VPMOVZXBW off+4(SI)(BX*4), Y3 \
	VPSUBW Y2, D, D \
	VPSUBW Y3, D, D \
	VPABSW D, D \
	VPMADDWD Y15, D, D

// func weightsSIMD(wt *byte, row *byte, n int)
TEXT ·weightsSIMD(SB), NOSPLIT, $0-24
	MOVQ wt+0(FP), DI
	MOVQ row+8(FP), SI
	MOVQ n+16(FP), CX
	VPCMPEQD Y15, Y15, Y15
	VPSRLW $15, Y15, Y15
	VPCMPEQD X14, X14, X14
	VPSRLW $15, X14, X14 // 1
	VPSLLW $2, X14, X13 // 4
	XORQ BX, BX
weloop:
	ALONG(0, Y0)
	ALONG(16, Y1)
	VPHADDD Y1, Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSDW X1, X0, X0
	VPSRLW $1, X0, X0
	VPSUBW X0, X13, X0
	VPMAXSW X14, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVQ X0, (DI)(BX*1)
	ADDQ $8, BX
	CMPQ BX, CX
	JLT weloop
	VZEROUPPER
	RET

// func countSIMD(bins *bin, row, wt *byte, n int)
TEXT ·countSIMD(SB), NOSPLIT, $0-32
	MOVQ bins+0(FP), DI
	MOVQ row+8(FP), SI
	MOVQ wt+16(FP), R8
	MOVQ n+24(FP), CX
	VMOVDQU qLow<>(SB), X15
coloop:
	MOVL (SI), AX
	VPMOVZXBD (SI), X0
	VPAND X15, X0, X0
	MOVL AX, BX
	MOVL AX, DX
	ANDL $0xf8, AX
	SHLL $8, AX // red's five bits, times 2048
	SHRL $5, BX
	ANDL $0x7e0, BX // green's six, times 32
	SHRL $19, DX
	ANDL $31, DX
	ORL BX, AX
	ORL DX, AX
	LEAQ (AX)(AX*4), AX
	MOVL (DI)(AX*4), BX
	CMPL BX, $(1<<27) // binCap
	JCC conext
	MOVBLZX (R8), DX
	ADDL DX, BX
	MOVL BX, (DI)(AX*4)
	VMOVD DX, X1
	VPBROADCASTD X1, X1
	VPMADDWD X1, X0, X0
	VPADDD 4(DI)(AX*4), X0, X0
	VMOVDQU X0, 4(DI)(AX*4)
conext:
	ADDQ $4, SI
	INCQ R8
	DECQ CX
	JNZ coloop
	VZEROUPPER
	RET

// func cellSIMD(pal, lo, hi *[4]int16, n int, near *[256]int32, in *[32]uint8)
TEXT ·cellSIMD(SB), NOSPLIT, $0-48
	MOVQ pal+0(FP), SI
	MOVQ lo+8(FP), AX
	MOVQ hi+16(FP), BX
	MOVQ n+24(FP), CX
	MOVQ near+32(FP), DI
	MOVQ in+40(FP), R8
	VPBROADCASTQ (AX), Y14
	VPBROADCASTQ (BX), Y15
	VPXOR Y13, Y13, Y13
	VPCMPEQD Y12, Y12, Y12
	VPSRLD $1, Y12, Y12 // the least of the largest distances
	XORQ DX, DX
	PCALIGN $32
cellall:
	VMOVDQU (SI)(DX*8), Y0
	VMOVDQU 32(SI)(DX*8), Y1
	VPSUBW Y14, Y0, Y2 // past the near side
	VPSUBW Y14, Y1, Y3
	VPSUBW Y0, Y15, Y4 // short of the far one
	VPSUBW Y1, Y15, Y5
	VPMAXSW Y2, Y4, Y6
	VPMAXSW Y3, Y5, Y7
	VPMINSW Y2, Y4, Y4
	VPMINSW Y3, Y5, Y5
	VPMINSW Y13, Y4, Y4 // less than 0 outside
	VPMINSW Y13, Y5, Y5
	VPMADDWD Y6, Y6, Y6
	VPMADDWD Y7, Y7, Y7
	VPMADDWD Y4, Y4, Y4
	VPMADDWD Y5, Y5, Y5
	VPHADDD Y7, Y6, Y6 // in another order, which the least does not mind
	VPHADDD Y5, Y4, Y4
	VPERMQ $0xd8, Y4, Y4
	VPMINSD Y6, Y12, Y12
	VMOVDQU Y4, (DI)(DX*4)
	ADDQ $8, DX
	CMPQ DX, CX
	JB cellall
	VEXTRACTI128 $1, Y12, X0
	VPMINSD X0, X12, X0
	VPSHUFD $0x4e, X0, X1
	VPMINSD X1, X0, X0
	VPSHUFD $0xb1, X0, X1
	VPMINSD X1, X0, X0
	VPBROADCASTD X0, Y0
	XORQ DX, DX
	PCALIGN $32
cellin:
	VMOVDQU (DI)(DX*4), Y1
	VPCMPGTD Y0, Y1, Y1
	VMOVMSKPS Y1, AX
	XORL $255, AX
	MOVB AX, (R8)
	INCQ R8
	ADDQ $8, DX
	CMPQ DX, CX
	JB cellin
	VZEROUPPER
	RET
