//go:build !purego

#include "textflag.h"

// Three bytes a pixel to four, and with the colours turned round.
DATA wide<>+0(SB)/8, $0x8005040380020100
DATA wide<>+8(SB)/8, $0x800b0a0980080706
DATA wide<>+16(SB)/8, $0x8003040580000102
DATA wide<>+24(SB)/8, $0x80090a0b80060708
GLOBL wide<>(SB), RODATA|NOPTR, $32

// And back.
DATA narrow<>+0(SB)/8, $0x0908060504020100
DATA narrow<>+8(SB)/8, $0x808080800e0d0c0a
DATA narrow<>+16(SB)/8, $0x090a040506000102
DATA narrow<>+24(SB)/8, $0x808080800c0d0e08
GLOBL narrow<>(SB), RODATA|NOPTR, $32

DATA turned<>+0(SB)/8, $0x0704050603000102
DATA turned<>+8(SB)/8, $0x0f0c0d0e0b08090a
GLOBL turned<>(SB), RODATA|NOPTR, $16

// func expandSIMD(dst, src *byte, n int, turn bool)
TEXT ·expandSIMD(SB), NOSPLIT, $0-25
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVBLZX turn+24(FP), AX
	SHLQ $4, AX
	LEAQ wide<>(SB), BX
	VBROADCASTI128 (BX)(AX*1), Y1
	VPCMPEQD Y2, Y2, Y2
	VPSLLD $24, Y2, Y2
eight:
	VMOVDQU (SI), X0
	VINSERTI128 $1, 12(SI), Y0, Y0
	VPSHUFB Y1, Y0, Y0
	VPOR Y2, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $24, SI
	ADDQ $32, DI
	SUBQ $8, CX
	JNZ eight
	VZEROUPPER
	RET

// func packSIMD(dst, src *byte, n int, turn bool)
TEXT ·packSIMD(SB), NOSPLIT, $0-25
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVBLZX turn+24(FP), AX
	SHLQ $4, AX
	LEAQ narrow<>(SB), BX
	VBROADCASTI128 (BX)(AX*1), Y1
eight:
	VMOVDQU (SI), Y0
	VPSHUFB Y1, Y0, Y0
	VMOVDQU X0, (DI)
	VEXTRACTI128 $1, Y0, 12(DI)
	ADDQ $32, SI
	ADDQ $24, DI
	SUBQ $8, CX
	JNZ eight
	VZEROUPPER
	RET

// func swapSIMD(dst, src *byte, n int, solid uint32)
TEXT ·swapSIMD(SB), NOSPLIT, $0-28
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVL solid+24(FP), AX
	VMOVD AX, X2
	VPBROADCASTD X2, Y2
	VBROADCASTI128 turned<>(SB), Y1
eight:
	VMOVDQU (SI), Y0
	VPSHUFB Y1, Y0, Y0
	VPOR Y2, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $8, CX
	JNZ eight
	VZEROUPPER
	RET

// func undeltaSIMD(row *byte, bpp, n int)
TEXT ·undeltaSIMD(SB), NOSPLIT, $0-24
	MOVQ row+0(FP), DI
	MOVQ bpp+8(FP), DX
	MOVQ n+16(FP), CX
	VMOVD (DI), X0
	ADDQ DX, DI
	VMOVD (DI), X1
one:
	VPADDB X1, X0, X0
	VMOVD (DI)(DX*1), X1
	VMOVD X0, (DI)
	ADDQ DX, DI
	DECQ CX
	JNZ one
	VMOVD X1, (DI)
	RET
