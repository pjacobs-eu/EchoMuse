/* Off-target check for em-slot: the real functions against a NAND in memory.
 *
 *   cc -O2 -Wall -Wextra -Werror -o /tmp/emslotcheck emslotcheck.c && /tmp/emslotcheck
 *
 * The memory flash behaves as NAND does where it matters here: an erase sets
 * a block to 0xFF, a write can only clear bits, and a block can be bad.
 */
#define EMSLOT_NO_MAIN
#include "emslot.c"

static int fails;
#define CHECK(c) do { if (!(c)) { fails++; printf("FAIL %s:%d %s\n", __FILE__, __LINE__, #c); } } while (0)

struct mem {
    unsigned char *b;
    uint64_t size;
    int bad[512];
    int erases, writes;
    int corrupt_block;      /* a write to this block flips a byte; -1 none */
    int fail_erase_block;
};

static int x_rd(void *c, uint64_t off, void *buf, size_t n)
{
    struct mem *m = c;
    if (off + n > m->size) return -1;
    memcpy(buf, m->b + off, n);
    return 0;
}
static int x_wr(void *c, uint64_t off, const void *buf, size_t n)
{
    struct mem *m = c;
    if (off + n > m->size || off % ERASE_BYTES || n != ERASE_BYTES) return -1;
    for (size_t i = 0; i < n; i++)
        m->b[off + i] &= ((const unsigned char *)buf)[i];
    if (m->corrupt_block == (int)(off / ERASE_BYTES))
        m->b[off + 100] ^= 0x10;
    m->writes++;
    return 0;
}
static int x_erase(void *c, uint64_t off)
{
    struct mem *m = c;
    if (off + ERASE_BYTES > m->size || off % ERASE_BYTES) return -1;
    if (m->fail_erase_block == (int)(off / ERASE_BYTES)) return -1;
    memset(m->b + off, 0xFF, ERASE_BYTES);
    m->erases++;
    return 0;
}
static int x_isbad(void *c, uint64_t off)
{
    return ((struct mem *)c)->bad[off / ERASE_BYTES];
}

static struct nand mk(struct mem *m, uint64_t size, unsigned char fill)
{
    memset(m, 0, sizeof *m);
    m->b = malloc(size);
    memset(m->b, fill, size);
    m->size = size;
    m->corrupt_block = m->fail_erase_block = -1;
    struct nand n = { size, ERASE_BYTES, m, x_rd, x_wr, x_erase, x_isbad };
    return n;
}

static int count_valid(struct mem *m)
{
    int k = 0;
    for (int i = 0; i < MISC_BLOCKS; i++)
        k += !memcmp(m->b + (size_t)i * ERASE_BYTES + SIG_OFF, SIG, sizeof SIG);
    return k;
}

/* misc as 03K9 had it: one record, the rest erased. */
static struct nand mk_misc(struct mem *m, int at, unsigned char a, unsigned char b)
{
    struct nand n = mk(m, (uint64_t)MISC_BLOCKS * ERASE_BYTES, 0xFF);
    unsigned char *r = m->b + (size_t)at * ERASE_BYTES;
    memset(r, 0, 4096);
    memcpy(r + SIG_OFF, SIG, sizeof SIG);
    r[SLOT_OFF] = a;
    r[SLOT_OFF + 1] = b;
    return n;
}

static void slots(struct mem *m, unsigned char *a, unsigned char *b, int *at)
{
    *at = -1;
    for (int i = 0; i < MISC_BLOCKS && *at < 0; i++) {
        unsigned char *r = m->b + (size_t)i * ERASE_BYTES;
        if (!memcmp(r + SIG_OFF, SIG, sizeof SIG)) {
            *at = i;
            *a = r[SLOT_OFF];
            *b = r[SLOT_OFF + 1];
        }
    }
}

int main(void)
{
    /* The kernel's view of a boot partition: 64 MB, of which the slot is the
     * first 0xF40000. What lies behind belongs to someone else. */
    const uint64_t WINDOW = 0x4000000;
    size_t len = 9 * ERASE_BYTES + 12345;
    unsigned char *img = malloc(SLOT_BYTES + 1);
    for (size_t i = 0; i < SLOT_BYTES + 1; i++) img[i] = (unsigned char)(i * 7 + (i >> 9));
    memcpy(img, "ANDROID!", 8);

    struct mem m;
    struct nand n = mk(&m, WINDOW, 0x5A);
    int changed;
    CHECK(slot_write(&n, img, len, &changed) == 0 && changed == 10);
    CHECK(slot_verify(&n, img, len) == 0);
    CHECK(!memcmp(m.b, img, len));
    int clean = 1;
    for (uint64_t i = 10 * (uint64_t)ERASE_BYTES; i < WINDOW; i++) clean &= m.b[i] == 0x5A;
    CHECK(clean);                              /* nothing past the image's blocks */
    CHECK(slot_write(&n, img, len, &changed) == 0 && changed == 0);   /* idempotent */
    img[5 * ERASE_BYTES + 3] ^= 1;
    CHECK(slot_verify(&n, img, len) != 0);
    CHECK(slot_write(&n, img, len, &changed) == 0 && changed == 1);
    CHECK(slot_verify(&n, img, len) == 0);

    /* A full-size image fills the slot and not one byte more. */
    CHECK(slot_write(&n, img, SLOT_BYTES, &changed) == 0);
    clean = 1;
    for (uint64_t i = SLOT_BYTES; i < WINDOW; i++) clean &= m.b[i] == 0x5A;
    CHECK(clean);
    CHECK(slot_write(&n, img, SLOT_BYTES + 1, &changed) != 0);

    /* Refusals leave the flash alone. */
    m.bad[61] = 1;                             /* first block past the slot: not ours */
    CHECK(slot_write(&n, img, len, &changed) == 0);
    m.bad[61] = 0;
    int e0 = m.erases, w0 = m.writes;
    img[ERASE_BYTES] ^= 2;                     /* so each refused write had work to do */
    m.bad[60] = 1;                             /* the slot's last block */
    CHECK(slot_write(&n, img, len, &changed) != 0);
    m.bad[60] = 0; m.bad[2] = -1;              /* cannot be asked */
    CHECK(slot_write(&n, img, len, &changed) != 0);
    m.bad[2] = 0;
    unsigned char keep = img[0];
    img[0] = 'X';
    CHECK(slot_write(&n, img, len, &changed) != 0);
    img[0] = keep;
    CHECK(slot_write(&n, img, 100, &changed) != 0);
    CHECK(m.erases == e0 && m.writes == w0);
    struct nand odd = n;
    odd.erasesize = 0x20000;
    CHECK(slot_write(&odd, img, len, &changed) != 0);
    odd = n; odd.size = SLOT_BYTES - ERASE_BYTES;
    CHECK(slot_write(&odd, img, len, &changed) != 0);
    CHECK(m.erases == e0 && m.writes == w0);

    /* A block that does not take the write is reported, not passed over. */
    img[7 * ERASE_BYTES] ^= 0x40;
    m.corrupt_block = 7;
    CHECK(slot_write(&n, img, len, &changed) != 0);
    m.corrupt_block = -1;
    CHECK(slot_write(&n, img, len, &changed) == 0 && slot_verify(&n, img, len) == 0);
    free(m.b);

    /* ── The slot record ── */
    unsigned char a, b;
    int at;
    struct mem s;
    struct nand misc = mk_misc(&s, 2, 0x8f, 0x8e);
    struct record r;
    CHECK(record_load(&misc, &r) == 0 && r.at == 2 && record_active(&r) == 0);

    CHECK(do_activate(&misc, 1) == 0);
    slots(&s, &a, &b, &at);
    CHECK(a == 0x8e && b == 0x7f && at != 2 && count_valid(&s) == 1);
    CHECK(record_load(&misc, &r) == 0 && record_active(&r) == 1);

    CHECK(do_confirm(&misc, 1) == 0);
    slots(&s, &a, &b, &at);
    CHECK(a == 0x8e && b == 0x8f && count_valid(&s) == 1);
    e0 = s.erases; w0 = s.writes;
    CHECK(do_confirm(&misc, 1) == 0 && s.erases == e0 && s.writes == w0);
    CHECK(do_expire(&misc, 1) == 0 && s.erases == e0 && s.writes == w0);

    /* On trial and never confirmed: back to the good one. */
    CHECK(do_activate(&misc, 0) == 0);
    slots(&s, &a, &b, &at);
    CHECK(a == 0x7f && b == 0x8e);
    CHECK(do_expire(&misc, 0) == EXIT_REBOOT);
    slots(&s, &a, &b, &at);
    CHECK(a == 0x0e && b == 0x8f && count_valid(&s) == 1);
    CHECK(record_load(&misc, &r) == 0 && record_active(&r) == 1);

    /* Attempts counted down by the bootloader are still a trial. */
    free(s.b);
    misc = mk_misc(&s, 0, 0x3f, 0x8e);
    CHECK(do_expire(&misc, 0) == EXIT_REBOOT);
    slots(&s, &a, &b, &at);
    CHECK(a == 0x0e && b == 0x8f);

    /* The other slot is not known good: stay, write nothing. */
    free(s.b);
    misc = mk_misc(&s, 0, 0x7f, 0x6e);
    e0 = s.erases;
    CHECK(do_expire(&misc, 0) == 0 && s.erases == e0 && s.writes == 0);

    /* A record that will not read back leaves the old one standing. */
    free(s.b);
    misc = mk_misc(&s, 3, 0x8f, 0x8e);
    s.corrupt_block = 0;                       /* the spare it will pick */
    CHECK(do_activate(&misc, 1) != 0);
    slots(&s, &a, &b, &at);
    CHECK(at == 3 && a == 0x8f && b == 0x8e && count_valid(&s) == 1);
    s.corrupt_block = -1;

    /* The old record cannot be erased: said so, and a valid record remains. */
    s.fail_erase_block = 3;
    CHECK(do_activate(&misc, 1) != 0);
    CHECK(count_valid(&s) == 2);
    s.fail_erase_block = -1;

    /* No erased block, no record, a bad block where the record was. */
    free(s.b);
    misc = mk_misc(&s, 1, 0x8f, 0x8e);
    for (int i = 0; i < MISC_BLOCKS; i++) if (i != 1) s.b[(size_t)i * ERASE_BYTES + 9] = 0;
    CHECK(do_activate(&misc, 1) != 0);
    slots(&s, &a, &b, &at);
    CHECK(at == 1 && a == 0x8f && b == 0x8e);
    memset(s.b, 0xFF, s.size);
    CHECK(do_activate(&misc, 1) != 0 && s.writes == 0);
    free(s.b);
    misc = mk_misc(&s, 0, 0x8f, 0x8e);
    s.bad[0] = 1;
    CHECK(record_load(&misc, &r) != 0);
    free(s.b);
    misc = mk_misc(&s, 0, 0xff, 0x8e);
    CHECK(record_load(&misc, &r) != 0);
    free(s.b);
    misc = mk_misc(&s, 0, 0x00, 0x00);
    CHECK(record_load(&misc, &r) != 0);
    struct nand small = misc;
    small.size = 4 * ERASE_BYTES;
    CHECK(record_load(&small, &r) != 0);

    /* ── Text the kernel gives us ── */
    CHECK(running_slot("console=tty0 androidboot.slot_suffix=_a rootwait") == 0);
    CHECK(running_slot("androidboot.slot_suffix=_b\n") == 1);
    CHECK(running_slot("x androidboot.slot_suffix=_b") == 1);
    CHECK(running_slot("xandroidboot.slot_suffix=_b") == -1);
    CHECK(running_slot("androidboot.slot_suffix=_c") == -1);
    CHECK(running_slot("androidboot.slot_suffix=_ab") == -1);
    CHECK(running_slot("") == -1);
    static const char mtd[] =
        "dev:    size   erasesize  name\n"
        "mtd9: 00200000 00040000 \"misc\"\n"
        "mtd13: 04000000 00040000 \"boot_a\"\n"
        "mtd15: 04000000 00040000 \"boot_b\"\n"
        "mtd17: 1bf00000 00040000 \"userdata\"\n";
    CHECK(mtd_number(mtd, "misc") == 9);
    CHECK(mtd_number(mtd, "boot_a") == 13 && mtd_number(mtd, "boot_b") == 15);
    CHECK(mtd_number(mtd, "boot") == -1 && mtd_number(mtd, "oot_a") == -1);
    CHECK(mtd_number(mtd, "data") == -1);
    CHECK(slot_index("a") == 0 && slot_index("b") == 1 && slot_index("ab") == -1
          && slot_index("c") == -1 && slot_index("") == -1);

    printf(fails ? "%d FAILED\n" : "emslotcheck: all passed\n", fails);
    return fails != 0;
}
