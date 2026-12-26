//go:build amd64 && !purego

#include "textflag.h"

// Where the tables of relaxTables start.
#define LENCOST  2072  // 259*8
#define DISTBITS 4144
#define DISTCOST 4400
#define ATBITS   4656
#define ATCOST   6760  // ATBITS + 263*8

DATA upTo3<>+0(SB)/8, $0x0003000200010000
GLOBL upTo3<>(SB), RODATA|NOPTR, $8

// func relaxSIMD(t *relaxTables, seg *byte, costs *uint32, lengths *uint16, kEnd int, minCost, cost float64)
//
// First the distance's part of the cost of each length, 3 to kEnd, set out
// at ATBITS and ATCOST, a segment's four at a time (what is written past its
// end the next segment writes over); then the costs, four lengths at a time,
// the last four again where their number is not a multiple of 4: those
// already worked out come out the same.
TEXT ·relaxSIMD(SB), NOSPLIT, $0-56
	MOVQ t+0(FP), DI
	MOVQ seg+8(FP), SI
	MOVQ kEnd+32(FP), DX
	MOVQ $3, AX

segment:
	MOVBLZX (SI), BX   // its last length, less 3
	ADDQ    $3, BX
	CMPQ    BX, DX
	CMOVQGT DX, BX
	MOVWLZX 1(SI), R9  // its distance
	ADDQ    $3, SI
	DECL    R9
	CMPL    R9, $2
	JCS     symbol
	BSRL    R9, CX     // the symbol, 2*(log2-1) and the two highest bits
	DECL    CX
	SHRL    CX, R9
	LEAL    (R9)(CX*2), R9

symbol:
	VBROADCASTSD DISTBITS(DI)(R9*8), Y0
	VBROADCASTSD DISTCOST(DI)(R9*8), Y1

fill:
	VMOVUPD Y0, ATBITS(DI)(AX*8)
	VMOVUPD Y1, ATCOST(DI)(AX*8)
	ADDQ    $4, AX
	CMPQ    AX, BX
	JLE     fill
	LEAQ    1(BX), AX
	CMPQ    AX, DX
	JLE     segment

	MOVQ         costs+16(FP), R8
	MOVQ         lengths+24(FP), R10
	VBROADCASTSD minCost+40(FP), Y14
	VBROADCASTSD cost+48(FP), Y13
	VMOVQ        upTo3<>(SB), X12
	LEAQ         -3(DX), R11 // the last four
	MOVQ         $3, AX

four:
	CMPQ         AX, R11
	CMOVQGT      R11, AX
	VMOVUPD      (DI)(AX*8), Y0
	VADDPD       ATBITS(DI)(AX*8), Y0, Y0
	VADDPD       LENCOST(DI)(AX*8), Y0, Y0
	VADDPD       ATCOST(DI)(AX*8), Y0, Y0
	VADDPD       Y13, Y0, Y0
	VMOVUPS      (R8)(AX*4), X4
	VCVTPS2PD    X4, Y1
	VCMPPD       $0x1E, Y14, Y1, Y2 // the cost there above the least it can be
	VCMPPD       $0x11, Y1, Y0, Y3  // and above the new one
	VANDPD       Y3, Y2, Y2
	VEXTRACTF128 $1, Y2, X3
	VSHUFPS      $0x88, X3, X2, X2
	VCVTPD2PSY   Y0, X0
	VBLENDVPS    X2, X0, X4, X4
	VMOVUPS      X4, (R8)(AX*4)
	VPACKSSDW    X2, X2, X2
	VMOVD        AX, X5
	VPBROADCASTW X5, X5
	VPADDW       X12, X5, X5
	VMOVQ        (R10)(AX*2), X6
	VPBLENDVB    X2, X5, X6, X6
	VMOVQ        X6, (R10)(AX*2)
	ADDQ         $4, AX
	CMPQ         AX, DX
	JLE          four
	VZEROUPPER
	RET
