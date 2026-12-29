.syntax unified
.arm
.text
.global _start
_start:
    push {r4, r5, r7, lr}
    adr r12, mailbox
    ldr r0, [r12]
    ldr r1, [r12, #4]
    ldr r2, [r12, #8]
    ldr r3, [r12, #12]
    ldr r4, [r12, #16]
    ldr r5, [r12, #20]
    ldr r7, [r12, #24]
    ldr r12, [r12, #28]
    cmp r7, r12
    beq copy_words
    add r12, r12, #1
    cmp r7, r12
    beq jump_out
    svc #0
    pop {r4, r5, r7, pc}
copy_words:
    ldr r3, [r0], #4
    str r3, [r1], #4
    subs r2, r2, #4
    bne copy_words
    pop {r4, r5, r7, pc}
jump_out:
    mov r12, r0
    mov sp, r1
    mov r0, #0
    mov r1, #0
    mov lr, #0
    bx r12
    .balign 16
mailbox:
    .word 0x11111111
    .word 0x22222222
    .word 0x33333333
    .word 0x44444444
    .word 0x55555555
    .word 0x66666666
    .word 0x77777777
    .word 0x7ffffffe
