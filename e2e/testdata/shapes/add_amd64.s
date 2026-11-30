#include "textflag.h"
#include "go_asm.h"

// The go_asm.h include makes compile write -asmhdr.
#define UNUSED Offset__size

TEXT ·add(SB), NOSPLIT, $0-24
	MOVQ a+0(FP), AX
	ADDQ b+8(FP), AX
	MOVQ AX, ret+16(FP)
	RET
