using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;

internal static class Program
{
    [DllImport("libc.so.6", SetLastError = true)]
    private static extern IntPtr mmap(IntPtr addr, uint length, int prot, int flags, int fd, uint offset);

    [DllImport("libc.so.6", SetLastError = true)]
    private static extern int munmap(IntPtr addr, uint length);

    [UnmanagedFunctionPointer(CallingConvention.Cdecl)]
    private delegate void EnterFn(IntPtr entry, IntPtr words, uint count, IntPtr newsp);

    // ARMv7 trampoline:
    //   mov r12, r0      ; entry
    //   mov sp, r3       ; new stack (points at argc)
    // 1:subs r2, r2, #1
    //   ldr r0, [r1, r2, lsl #2]
    //   str r0, [sp, r2, lsl #2]
    //   bne 1b
    //   mov r0, #0
    //   mov lr, #0
    //   bx r12
    private static readonly byte[] Trampoline =
    {
        0x00, 0xc0, 0xa0, 0xe1,
        0x03, 0xd0, 0xa0, 0xe1,
        0x01, 0x20, 0x52, 0xe2,
        0x02, 0x01, 0x91, 0xe7,
        0x02, 0x01, 0x8d, 0xe7,
        0xfb, 0xff, 0xff, 0x1a,
        0x00, 0x00, 0xa0, 0xe3,
        0x00, 0xe0, 0xa0, 0xe3,
        0x1c, 0xff, 0x2f, 0xe1,
    };

    private const int ProtRwx = 7;
    private const int MapPrivate = 0x02;
    private const int MapFixed = 0x10;
    private const int MapAnonymous = 0x20;
    private const int PageSize = 4096;

    private static uint U32(byte[] b, int off)
    {
        return (uint)(b[off] | (b[off + 1] << 8) | (b[off + 2] << 16) | (b[off + 3] << 24));
    }

    private static bool RangeFree(uint start, uint end)
    {
        foreach (string line in File.ReadAllLines("/proc/self/maps"))
        {
            int dash = line.IndexOf('-');
            if (dash < 0) continue;
            int sp = line.IndexOf(' ', dash);
            if (sp < 0) continue;
            uint a = uint.Parse(line.Substring(0, dash), NumberStyles.HexNumber, CultureInfo.InvariantCulture);
            uint b = uint.Parse(line.Substring(dash + 1, sp - dash - 1), NumberStyles.HexNumber, CultureInfo.InvariantCulture);
            if (a < end && b > start)
            {
                Console.WriteLine("overlap: wanted " + start.ToString("x8") + "-" + end.ToString("x8") + " with " + line);
                return false;
            }
        }
        return true;
    }

    private static List<string> SplitZ(byte[] raw)
    {
        var list = new List<string>();
        int start = 0;
        for (int i = 0; i < raw.Length; i++)
        {
            if (raw[i] == 0)
            {
                if (i > start) list.Add(Encoding.UTF8.GetString(raw, start, i - start));
                start = i + 1;
            }
        }
        return list;
    }

    private static int Main(string[] args)
    {
        if (args.Length < 1)
        {
            Console.WriteLine("usage: goloader <elf> [args...]");
            return 2;
        }
        string elfPath = args[0];
        byte[] elf = File.ReadAllBytes(elfPath);
        if (elf.Length < 52 || elf[0] != 0x7f || elf[1] != (byte)'E' || elf[2] != (byte)'L' || elf[3] != (byte)'F' ||
            elf[4] != 1 || elf[5] != 1)
        {
            Console.WriteLine("not ELF32 little-endian");
            return 3;
        }
        ushort machine = (ushort)(elf[18] | (elf[19] << 8));
        uint entry = U32(elf, 24);
        uint phoff = U32(elf, 28);
        ushort phentsize = (ushort)(elf[42] | (elf[43] << 8));
        ushort phnum = (ushort)(elf[44] | (elf[45] << 8));
        Console.WriteLine("ELF machine=" + machine + " entry=0x" + entry.ToString("x8") + " phnum=" + phnum);

        var loads = new List<uint[]>();
        for (int i = 0; i < phnum; i++)
        {
            int o = (int)phoff + i * phentsize;
            uint type = U32(elf, o);
            if (type != 1) continue;
            uint off = U32(elf, o + 4);
            uint vaddr = U32(elf, o + 8);
            uint filesz = U32(elf, o + 16);
            uint memsz = U32(elf, o + 20);
            uint flags = U32(elf, o + 24);
            loads.Add(new[] { off, vaddr, filesz, memsz, flags });
        }

        foreach (uint[] l in loads)
        {
            uint off = l[0], vaddr = l[1], filesz = l[2], memsz = l[3];
            uint mstart = vaddr & ~(uint)(PageSize - 1);
            uint mend = (vaddr + memsz + PageSize - 1) & ~(uint)(PageSize - 1);
            if (mend < vaddr || mend > 0xc0000000u)
            {
                Console.WriteLine("bad vaddr range 0x" + vaddr.ToString("x8"));
                return 4;
            }
            if (!RangeFree(mstart, mend))
            {
                Console.WriteLine("address range busy");
                return 5;
            }
            IntPtr p = mmap(new IntPtr((int)mstart), mend - mstart, ProtRwx, MapPrivate | MapAnonymous | MapFixed, -1, 0);
            if (p == new IntPtr(-1) || (uint)p.ToInt32() != mstart)
            {
                Console.WriteLine("mmap 0x" + mstart.ToString("x8") + " len 0x" + (mend - mstart).ToString("x8") +
                                  " FAIL errno=" + Marshal.GetLastWin32Error() + " got=" + p);
                return 6;
            }
            if (filesz > 0)
            {
                Marshal.Copy(elf, (int)off, new IntPtr((int)vaddr), (int)filesz);
            }
            Console.WriteLine("mapped 0x" + mstart.ToString("x8") + "..0x" + mend.ToString("x8") +
                              " filesz=0x" + filesz.ToString("x") + " memsz=0x" + memsz.ToString("x") +
                              " flags=" + l[4]);
        }

        // Build argv strings.
        var argPtrs = new List<IntPtr>();
        var keep = new List<IntPtr>();
        for (int i = 0; i < args.Length; i++)
        {
            string s = (i == 0) ? elfPath : args[i];
            IntPtr p = Marshal.StringToHGlobalAnsi(s);
            keep.Add(p);
            argPtrs.Add(p);
        }

        // Build envp strings from the real environment.
        var envPtrs = new List<IntPtr>();
        byte[] envRaw = File.ReadAllBytes("/proc/self/environ");
        foreach (string s in SplitZ(envRaw))
        {
            IntPtr p = Marshal.StringToHGlobalAnsi(s);
            keep.Add(p);
            envPtrs.Add(p);
        }

        // Build auxv pairs from the current process.
        var auxWords = new List<uint>();
        byte[] auxRaw = File.ReadAllBytes("/proc/self/auxv");
        for (int i = 0; i + 7 < auxRaw.Length; i += 8)
        {
            uint k = U32(auxRaw, i);
            uint v = U32(auxRaw, i + 4);
            if (k == 0) break;
            auxWords.Add(k);
            auxWords.Add(v);
        }

        // Assemble initial stack words.
        var words = new List<uint>();
        words.Add((uint)argPtrs.Count);
        foreach (IntPtr p in argPtrs) words.Add(unchecked((uint)p.ToInt32()));
        words.Add(0);
        foreach (IntPtr p in envPtrs) words.Add(unchecked((uint)p.ToInt32()));
        words.Add(0);
        words.AddRange(auxWords);
        words.Add(0);
        words.Add(0);

        const uint StackSize = 1u << 20;
        IntPtr stack = mmap(IntPtr.Zero, StackSize, 3, MapPrivate | MapAnonymous, -1, 0);
        if (stack == new IntPtr(-1))
        {
            Console.WriteLine("stack mmap FAIL errno=" + Marshal.GetLastWin32Error());
            return 7;
        }
        uint top = unchecked((uint)stack.ToInt32() + StackSize);
        uint newSp = (top - (uint)(words.Count * 4)) & ~7u;
        for (int i = 0; i < words.Count; i++)
        {
            Marshal.WriteInt32(new IntPtr(unchecked((int)(newSp + (uint)(i * 4)))), unchecked((int)words[i]));
        }
        Console.WriteLine("stack=0x" + stack.ToString("x8") + " newSp=0x" + newSp.ToString("x8") +
                          " words=" + words.Count + " argv=" + argPtrs.Count + " env=" + envPtrs.Count +
                          " aux=" + (auxWords.Count / 2));

        IntPtr tramp = mmap(IntPtr.Zero, PageSize, ProtRwx, MapPrivate | MapAnonymous, -1, 0);
        if (tramp == new IntPtr(-1))
        {
            Console.WriteLine("tramp mmap FAIL errno=" + Marshal.GetLastWin32Error());
            return 8;
        }
        Marshal.Copy(Trampoline, 0, tramp, Trampoline.Length);
        Console.WriteLine("tramp=0x" + tramp.ToString("x8") + " jumping to 0x" + entry.ToString("x8"));
        Console.Out.Flush();

        EnterFn enter = Marshal.GetDelegateForFunctionPointer<EnterFn>(tramp);
        enter(new IntPtr(unchecked((int)entry)), new IntPtr(unchecked((int)newSp)), (uint)words.Count, new IntPtr(unchecked((int)newSp)));
        Console.WriteLine("entry returned");
        return 0;
    }
}
