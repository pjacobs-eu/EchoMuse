/* em-slot: write an inactive boot slot and switch slots on the Dot 3 with
 * clock (doebrite), from the running emOS.
 *
 * This is the only code in emOS that writes raw NAND on this board, and every
 * rule in it is there because the layout punishes a mistake:
 *
 *   - The kernel reports boot_a and boot_b as 64 MB each (0x4000000). The
 *     slots are 0xF40000 bytes on the flash; the rest of each window lies over
 *     tee2, the other boot slot, persist and the start of userdata (read off
 *     03K9, 2026-12-24). Nothing here reads, erases or writes past SLOT_BYTES.
 *   - The running slot is never written. An update goes to the other one.
 *   - A block is erased, written and read back before the next is touched,
 *     and a block that already holds the right bytes is left alone.
 *   - A bad block inside the slot refuses the whole write before anything is
 *     erased: the bootloader reads the slot linearly.
 *
 * The slot choice is the bootloader's record in `misc`: eight erase blocks,
 * the first one carrying the signature at 0x360 is the record, and one byte
 * per slot follows it (a at 0x365, b at 0x366):
 *
 *     bit 7      the slot has booted successfully
 *     bits 4-6   boot attempts left while it has not
 *     bits 0-3   priority; the higher one boots
 *
 * Stock is a=8f b=8e. A new record is written to an erased block and read
 * back BEFORE the old one is erased, so a power cut leaves a valid record
 * either way. Partitions are found by NAME in /proc/mtd, never by number.
 *
 *   em-slot status
 *   em-slot write <a|b> <image>     the other slot only; verifies as it goes
 *   em-slot verify <a|b> <image>
 *   em-slot activate <a|b>          boot it next, on trial (7 attempts)
 *   em-slot confirm                 the running slot has booted successfully
 *   em-slot expire                  the running slot is still on trial: go
 *                                   back to the other one. Exit 10 = reboot.
 *
 * emslotcheck.c #includes this file and drives the same functions against a
 * NAND held in memory.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/stat.h>
#include <sys/sysmacros.h>
#include <sys/types.h>
#include <unistd.h>

#define SLOT_BYTES   0xF40000u      /* a boot slot on the flash */
#define ERASE_BYTES  0x40000u
#define MISC_BLOCKS  8
#define SIG_OFF      0x360
#define SLOT_OFF     0x365
static const unsigned char SIG[5] = { 0, 'A', 'B', 'B', 1 };

#define SUCCESS_BIT  0x80
#define TRIAL_BYTE   0x7f           /* priority 15, seven attempts, not yet good */
#define EXIT_REBOOT  10

/* The flash, as four operations, so the check can stand in a memory one. */
struct nand {
    uint64_t size;
    uint32_t erasesize;
    void *ctx;
    int (*rd)(void *ctx, uint64_t off, void *buf, size_t n);
    int (*wr)(void *ctx, uint64_t off, const void *buf, size_t n);
    int (*erase)(void *ctx, uint64_t off);
    int (*isbad)(void *ctx, uint64_t off);   /* 1 bad, 0 good, -1 unknown */
};

static int say(const char *fmt, const char *arg)
{
    fprintf(stderr, "em-slot: ");
    fprintf(stderr, fmt, arg);
    fputc('\n', stderr);
    return -1;
}

/* ── A boot slot ─────────────────────────────────────────────────────────── */

static int slot_geometry_ok(const struct nand *n)
{
    return n->erasesize == ERASE_BYTES && n->size >= SLOT_BYTES;
}

/* -1 if any block of the slot is bad or cannot be asked. */
static int slot_blocks_good(const struct nand *n)
{
    for (uint64_t off = 0; off < SLOT_BYTES; off += ERASE_BYTES)
        if (n->isbad(n->ctx, off) != 0)
            return -1;
    return 0;
}

/* The image as the slot will hold it: `len` bytes, the rest of the last
 * block 0xFF. Returns bytes placed in `blk`, always one erase block. */
static void image_block(const unsigned char *img, size_t len, uint64_t off,
                        unsigned char *blk)
{
    memset(blk, 0xFF, ERASE_BYTES);
    if (off < len) {
        size_t n = len - off < ERASE_BYTES ? len - off : ERASE_BYTES;
        memcpy(blk, img + off, n);
    }
}

static int image_ok(const unsigned char *img, size_t len)
{
    return len >= 4096 && len <= SLOT_BYTES && !memcmp(img, "ANDROID!", 8);
}

/* 0 when the slot holds the image. */
static int slot_verify(const struct nand *n, const unsigned char *img, size_t len)
{
    unsigned char *want = malloc(ERASE_BYTES), *have = malloc(ERASE_BYTES);
    int rc = -1;
    if (!want || !have || !slot_geometry_ok(n) || !image_ok(img, len))
        goto out;
    for (uint64_t off = 0; off < len; off += ERASE_BYTES) {
        image_block(img, len, off, want);
        if (n->rd(n->ctx, off, have, ERASE_BYTES) || memcmp(want, have, ERASE_BYTES))
            goto out;
    }
    rc = 0;
out:
    free(want);
    free(have);
    return rc;
}

/* Write the image into the slot. Blocks past the image are left as they are:
 * the bootloader reads only the length the image states. `written` counts the
 * blocks that had to change. */
static int slot_write(const struct nand *n, const unsigned char *img, size_t len,
                      int *written)
{
    unsigned char *want = malloc(ERASE_BYTES), *have = malloc(ERASE_BYTES);
    int rc = -1;
    *written = 0;
    if (!want || !have)
        goto out;
    if (!slot_geometry_ok(n)) {
        say("the slot is not %s", "0x40000-byte blocks holding 0xF40000 bytes");
        goto out;
    }
    if (!image_ok(img, len)) {
        say("%s", "not a boot image that fits the slot");
        goto out;
    }
    if (slot_blocks_good(n)) {
        say("%s", "a block inside the slot is bad or unreadable; nothing written");
        goto out;
    }
    for (uint64_t off = 0; off < len; off += ERASE_BYTES) {
        image_block(img, len, off, want);
        if (!n->rd(n->ctx, off, have, ERASE_BYTES) && !memcmp(want, have, ERASE_BYTES))
            continue;
        if (n->erase(n->ctx, off) || n->wr(n->ctx, off, want, ERASE_BYTES)
                || n->rd(n->ctx, off, have, ERASE_BYTES)
                || memcmp(want, have, ERASE_BYTES)) {
            say("%s", "a block did not read back as written; the slot is incomplete");
            goto out;
        }
        ++*written;
    }
    rc = 0;
out:
    free(want);
    free(have);
    return rc;
}

/* ── The slot record in misc ─────────────────────────────────────────────── */

struct record {
    unsigned char *blk;      /* the whole erase block */
    int at;                  /* which block held it */
    int valid[MISC_BLOCKS];
    int spare;               /* an erased good block, or -1 */
};

static int misc_geometry_ok(const struct nand *n)
{
    return n->erasesize == ERASE_BYTES && n->size == (uint64_t)MISC_BLOCKS * ERASE_BYTES;
}

static int all_ff(const unsigned char *p, size_t n)
{
    for (size_t i = 0; i < n; i++)
        if (p[i] != 0xFF)
            return 0;
    return 1;
}

static int slot_byte_sane(unsigned char v)
{
    return v != 0xFF;
}

/* The first block carrying the signature is the record. */
static int record_load(const struct nand *n, struct record *r)
{
    unsigned char *buf = malloc(ERASE_BYTES);
    r->blk = malloc(ERASE_BYTES);
    r->at = r->spare = -1;
    if (!buf || !r->blk || !misc_geometry_ok(n)) {
        free(buf);
        return say("%s", "misc is not eight 0x40000-byte blocks");
    }
    for (int i = 0; i < MISC_BLOCKS; i++) {
        uint64_t off = (uint64_t)i * ERASE_BYTES;
        r->valid[i] = 0;
        if (n->isbad(n->ctx, off) != 0 || n->rd(n->ctx, off, buf, ERASE_BYTES))
            continue;
        if (!memcmp(buf + SIG_OFF, SIG, sizeof SIG)) {
            r->valid[i] = 1;
            if (r->at < 0) {
                r->at = i;
                memcpy(r->blk, buf, ERASE_BYTES);
            }
        } else if (r->spare < 0 && all_ff(buf, ERASE_BYTES)) {
            r->spare = i;
        }
    }
    free(buf);
    if (r->at < 0)
        return say("%s", "misc holds no slot record; one is never invented");
    if (!slot_byte_sane(r->blk[SLOT_OFF]) || !slot_byte_sane(r->blk[SLOT_OFF + 1])
            || (!r->blk[SLOT_OFF] && !r->blk[SLOT_OFF + 1]))
        return say("%s", "the slot record does not read as one");
    return 0;
}

/* New record first, read back, and only then the old ones erased. */
static int record_store(const struct nand *n, struct record *r)
{
    unsigned char *back = malloc(ERASE_BYTES);
    int rc = -1;
    if (!back)
        return -1;
    if (r->spare < 0) {
        say("%s", "misc has no erased block to take the new record; unchanged");
        goto out;
    }
    uint64_t off = (uint64_t)r->spare * ERASE_BYTES;
    if (n->erase(n->ctx, off) || n->wr(n->ctx, off, r->blk, ERASE_BYTES)
            || n->rd(n->ctx, off, back, ERASE_BYTES)
            || memcmp(back, r->blk, ERASE_BYTES)) {
        /* The old record is still there and still first or still valid. */
        n->erase(n->ctx, off);
        say("%s", "the new slot record did not read back; the old one stands");
        goto out;
    }
    rc = 0;
    for (int i = 0; i < MISC_BLOCKS; i++)
        if (r->valid[i] && n->erase(n->ctx, (uint64_t)i * ERASE_BYTES))
            rc = -1;
    if (rc)
        say("%s", "an old slot record could not be erased");
out:
    free(back);
    return rc;
}

static int slot_index(const char *s)
{
    if (s && (s[0] == 'a' || s[0] == 'b') && !s[1])
        return s[0] - 'a';
    return -1;
}

/* Which slot the record boots: the higher priority among those that are
 * good or still have attempts. -1 if neither. */
static int record_active(const struct record *r)
{
    int best = -1, bp = -1;
    for (int i = 0; i < 2; i++) {
        unsigned char v = r->blk[SLOT_OFF + i];
        int bootable = (v & SUCCESS_BIT) || (v & 0x70);
        if (bootable && (v & 15) > bp) {
            bp = v & 15;
            best = i;
        }
    }
    return best;
}

static void record_prefer(struct record *r, int slot)
{
    unsigned char *sel = &r->blk[SLOT_OFF + slot], *oth = &r->blk[SLOT_OFF + !slot];
    *sel = (*sel & 0xf0) | 15;
    if ((*oth & 15) == 15)
        *oth = (*oth & 0xf0) | 14;
}

/* Boot `slot` next, on trial. */
static int do_activate(const struct nand *misc, int slot)
{
    struct record r;
    if (record_load(misc, &r))
        return -1;
    r.blk[SLOT_OFF + slot] = TRIAL_BYTE;
    record_prefer(&r, slot);
    return record_store(misc, &r);
}

/* The running slot has booted. Nothing is written when it already says so. */
static int do_confirm(const struct nand *misc, int running)
{
    struct record r;
    if (record_load(misc, &r))
        return -1;
    unsigned char *v = &r.blk[SLOT_OFF + running];
    if (*v & SUCCESS_BIT)
        return 0;
    *v = (*v & 15) | SUCCESS_BIT;
    return record_store(misc, &r);
}

/* The running slot never confirmed. If the other one is known good, prefer
 * it and take this one's attempts away. Returns EXIT_REBOOT when the caller
 * should reboot, 0 when there is nothing to do, -1 on failure. */
static int do_expire(const struct nand *misc, int running)
{
    struct record r;
    if (record_load(misc, &r))
        return -1;
    unsigned char *cur = &r.blk[SLOT_OFF + running], *oth = &r.blk[SLOT_OFF + !running];
    if (*cur & SUCCESS_BIT)
        return 0;
    if (!(*oth & SUCCESS_BIT)) {
        say("%s", "the other slot is not known good; staying on this one");
        return 0;
    }
    *cur &= 15;                      /* no attempts left, not good */
    record_prefer(&r, !running);
    return record_store(misc, &r) ? -1 : EXIT_REBOOT;
}

/* `androidboot.slot_suffix=_a` on the kernel command line. -1 if absent. */
static int running_slot(const char *cmdline)
{
    static const char key[] = "androidboot.slot_suffix=_";
    const char *p = cmdline;
    while ((p = strstr(p, key))) {
        if (p == cmdline || p[-1] == ' ') {
            char c = p[sizeof key - 1], e = p[sizeof key];
            if ((c == 'a' || c == 'b') && (e == ' ' || e == '\n' || e == 0))
                return c - 'a';
        }
        p++;
    }
    return -1;
}

/* The mtd number of the partition called `name` in /proc/mtd's text. */
static int mtd_number(const char *table, const char *name)
{
    char want[40];
    snprintf(want, sizeof want, "\"%s\"", name);
    const char *line = table;
    while (line && *line) {
        const char *eol = strchr(line, '\n');
        size_t len = eol ? (size_t)(eol - line) : strlen(line);
        int num;
        if (len > strlen(want) && sscanf(line, "mtd%d:", &num) == 1
                && !memcmp(line + len - strlen(want), want, strlen(want))
                && line[len - strlen(want) - 1] == ' ')
            return num;
        line = eol ? eol + 1 : NULL;
    }
    return -1;
}

#ifndef EMSLOT_NO_MAIN
/* ── The real flash ──────────────────────────────────────────────────────── */

struct mtd_info_user {
    uint8_t type;
    uint32_t flags, size, erasesize, writesize, oobsize;
    uint64_t padding;
};
struct erase_info_user { uint32_t start, length; };
#define MEMGETINFO     _IOR('M', 1, struct mtd_info_user)
#define MEMERASE       _IOW('M', 2, struct erase_info_user)
#define MEMGETBADBLOCK _IOW('M', 11, long long)

static int m_rd(void *c, uint64_t off, void *buf, size_t n)
{
    return pread(*(int *)c, buf, n, (off_t)off) == (ssize_t)n ? 0 : -1;
}
static int m_wr(void *c, uint64_t off, const void *buf, size_t n)
{
    return pwrite(*(int *)c, buf, n, (off_t)off) == (ssize_t)n ? 0 : -1;
}
static int m_erase(void *c, uint64_t off)
{
    struct erase_info_user e = { (uint32_t)off, ERASE_BYTES };
    return ioctl(*(int *)c, MEMERASE, &e) ? -1 : 0;
}
static int m_isbad(void *c, uint64_t off)
{
    long long o = (long long)off;
    int r = ioctl(*(int *)c, MEMGETBADBLOCK, &o);
    return r < 0 ? -1 : r > 0;
}

static char *slurp(const char *path, size_t *len, size_t max)
{
    int fd = open(path, O_RDONLY);
    if (fd < 0)
        return NULL;
    char *buf = malloc(max + 1);
    size_t got = 0;
    ssize_t k;
    while (buf && got < max && (k = read(fd, buf + got, max - got)) > 0)
        got += (size_t)k;
    /* One more byte means the file is larger than `max`. */
    char extra;
    if (buf && got == max && read(fd, &extra, 1) == 1) {
        free(buf);
        buf = NULL;
    }
    close(fd);
    if (buf)
        buf[got] = 0;
    if (len)
        *len = got;
    return buf;
}

/* emOS keeps no mtd nodes in /dev on this board, so one is made for this
 * call and gone again before anything is written through it. */
static int open_mtd(const char *name, int flags, struct nand *n, int *fd)
{
    char *table = slurp("/proc/mtd", NULL, 8192);
    int num = table ? mtd_number(table, name) : -1;
    free(table);
    if (num < 0)
        return say("no partition called %s", name);
    char node[64];
    snprintf(node, sizeof node, "/dev/.em-slot-%d-%d", (int)getpid(), num);
    unlink(node);
    if (mknod(node, S_IFCHR | 0600, makedev(90, num * 2)))
        return say("cannot make a node for %s", name);
    *fd = open(node, flags);
    unlink(node);
    if (*fd < 0)
        return say("cannot open %s", name);
    struct mtd_info_user info;
    if (ioctl(*fd, MEMGETINFO, &info))
        return say("%s is not flash", name);
    n->size = info.size;
    n->erasesize = info.erasesize;
    n->ctx = fd;
    n->rd = m_rd;
    n->wr = m_wr;
    n->erase = m_erase;
    n->isbad = m_isbad;
    return 0;
}

static int running(void)
{
    char *c = slurp("/proc/cmdline", NULL, 4096);
    int s = c ? running_slot(c) : -1;
    free(c);
    if (s < 0)
        say("%s", "the kernel command line does not name the running slot");
    return s;
}

int main(int argc, char **argv)
{
    const char *cmd = argc > 1 ? argv[1] : "";
    struct nand n;
    int fd = -1;

    if (!strcmp(cmd, "status") && argc == 2) {
        struct record r;
        int run = running();
        if (open_mtd("misc", O_RDONLY, &n, &fd) || record_load(&n, &r))
            return 1;
        int act = record_active(&r);
        printf("running=%c active=%c slot_a=%02x slot_b=%02x record_block=%d\n",
               run < 0 ? '?' : 'a' + run, act < 0 ? '?' : 'a' + act,
               r.blk[SLOT_OFF], r.blk[SLOT_OFF + 1], r.at);
        return 0;
    }
    if ((!strcmp(cmd, "write") || !strcmp(cmd, "verify")) && argc == 4) {
        int slot = slot_index(argv[2]), run = running(), writing = cmd[0] == 'w';
        if (slot < 0 || run < 0)
            return 1;
        if (writing && slot == run) {
            say("slot %s is the one running; it is never written", argv[2]);
            return 1;
        }
        size_t len;
        unsigned char *img = (unsigned char *)slurp(argv[3], &len, SLOT_BYTES);
        if (!img) {
            say("cannot read %s, or it is larger than a slot", argv[3]);
            return 1;
        }
        if (open_mtd(slot ? "boot_b" : "boot_a", writing ? O_RDWR : O_RDONLY, &n, &fd))
            return 1;
        if (!writing) {
            int bad = slot_verify(&n, img, len);
            printf("%s\n", bad ? "different" : "identical");
            return bad ? 1 : 0;
        }
        int changed;
        if (slot_write(&n, img, len, &changed) || slot_verify(&n, img, len))
            return 1;
        printf("slot %s holds the image (%d blocks changed)\n", argv[2], changed);
        return 0;
    }
    /* Read a partition out, for the controller to rebuild an image from the
     * device's own software (the lk the wrap restores, a boot slot as the
     * build reference). Read only: it opens O_RDONLY and never erases or
     * writes. `max` caps it; the default is the whole partition. */
    if (!strcmp(cmd, "dump") && (argc == 4 || argc == 5)) {
        uint64_t max = argc == 5 ? strtoull(argv[4], NULL, 0) : SLOT_BYTES;
        if (open_mtd(argv[2], O_RDONLY, &n, &fd))
            return 1;
        if (max > n.size)
            max = n.size;
        FILE *out = fopen(argv[3], "wb");
        unsigned char *blk = malloc(ERASE_BYTES);
        if (!out || !blk) {
            say("%s", "cannot open the output or allocate");
            return 1;
        }
        int rc = 0;
        for (uint64_t off = 0; off < max && !rc; off += ERASE_BYTES) {
            size_t want = max - off < ERASE_BYTES ? (size_t)(max - off) : ERASE_BYTES;
            if (n.rd(n.ctx, off, blk, want) || fwrite(blk, 1, want, out) != want)
                rc = say("%s", "a read did not complete; the dump is short");
        }
        free(blk);
        if (fclose(out))
            rc = say("%s", "the dump did not flush");
        if (rc)
            return 1;
        printf("dumped %s %llu bytes\n", argv[2], (unsigned long long)max);
        return 0;
    }
    if (!strcmp(cmd, "activate") && argc == 3) {
        int slot = slot_index(argv[2]);
        if (slot < 0 || open_mtd("misc", O_RDWR, &n, &fd))
            return 1;
        return do_activate(&n, slot) ? 1 : 0;
    }
    if ((!strcmp(cmd, "confirm") || !strcmp(cmd, "expire")) && argc == 2) {
        int run = running();
        if (run < 0 || open_mtd("misc", O_RDWR, &n, &fd))
            return 1;
        int rc = cmd[0] == 'c' ? do_confirm(&n, run) : do_expire(&n, run);
        return rc < 0 ? 1 : rc;
    }
    fprintf(stderr,
            "usage: em-slot status | write <a|b> <image> | verify <a|b> <image>\n"
            "       em-slot dump <partition> <out> [max]\n"
            "       em-slot activate <a|b> | confirm | expire\n");
    return 2;
}
#endif
