#!/usr/bin/env python3
"""Makes MOTIS's static Linux arm64 build acceptable to Android.

Android runs every app under a seccomp filter that allows only the system
calls its own C library makes, and kills a process making any other with
SIGSYS (the app then sees "exit 159"). MOTIS's release binary is linked
against musl, whose accept() makes the old `accept` call (202). Bionic only
ever uses `accept4` (242), so on a 64-bit phone MOTIS dies on the first
connection it accepts.

musl's accept is a wrapper that passes the call number and its three
arguments to __syscall_cp, with the 4th argument already 0:

    mov x6, #0 ; mov x5, #0 ; mov x4, #0 ; str x30, [sp, #-16]! ; mov x0, #202

Changing 202 to 242 makes it accept4(fd, addr, len, 0), which is the same
call. The pattern must occur exactly once, or nothing is changed.

Usage: patch_motis.py <binary>   (in place; running it again is a no-op)
"""
import sys

PREFIX = bytes.fromhex(
    "060080d2"  # mov x6, #0
    "050080d2"  # mov x5, #0
    "040080d2"  # mov x4, #0
    "fe0f1ff8"  # str x30, [sp, #-16]!
)
ACCEPT = bytes.fromhex("401980d2")  # mov x0, #202 (accept)
ACCEPT4 = bytes.fromhex("401e80d2")  # mov x0, #242 (accept4)


def main(path: str) -> int:
    data = bytearray(open(path, "rb").read())
    if data.count(PREFIX + ACCEPT4) == 1 and data.count(PREFIX + ACCEPT) == 0:
        print(f"{path}: already patched (accept -> accept4)")
        return 0
    if data.count(PREFIX + ACCEPT) != 1:
        print(f"{path}: musl's accept() not found exactly once; not patched", file=sys.stderr)
        return 1
    at = data.index(PREFIX + ACCEPT) + len(PREFIX)
    data[at : at + 4] = ACCEPT4
    open(path, "wb").write(data)
    print(f"{path}: accept -> accept4")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1]))
