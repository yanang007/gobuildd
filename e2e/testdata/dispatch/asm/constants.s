#include "go_asm.h"
#include "textflag.h"

// This assembler input makes the header an observable part of the build.
DATA ·magic+0(SB)/4, $const_Magic
GLOBL ·magic(SB), RODATA, $4
