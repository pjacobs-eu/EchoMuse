/* Prove init.c finds a NAND board's UBI volumes by name.
 *
 * On the Echo Dot 3 with clock (doebrite) /system and /data are UBI volumes,
 * and init picks them from what the kernel reports under /sys/class/ubi. A
 * wrong pick is silent in both directions: the other slot's /system mounts
 * and boots a userspace that does not match the kernel's modules, and a wrong
 * /data mounts an empty or foreign filesystem that the firmware then
 * provisions as new.
 *
 * The first tree is what 03K9 reported under Fire OS 6.5.7.4 on 2026-12-24,
 * booted from slot b. The rest are the layouts init must refuse.
 *
 *   cc -O2 -o ubicheck ubicheck.c && ./ubicheck
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#define LEDDIR "/tmp/emos-ubicheck"
#define main   init_main_unused
#include "init.c"
#undef main

static int fails;
static char root[64];

static void put(const char *rel, const char *text)
{
    char p[160];
    int n = snprintf(p, sizeof p, "%s/%s", root, rel);
    if (n < 0 || (size_t)n >= sizeof p)
        exit(2);
    mkparents(p);
    FILE *f = fopen(p, "w");
    if (!f) {
        perror(p);
        exit(2);
    }
    fputs(text, f);
    fclose(f);
}

static void vol(int u, int v, const char *name)
{
    char rel[96], text[80];
    snprintf(rel, sizeof rel, "class/ubi/ubi%d_%d/name", u, v);
    snprintf(text, sizeof text, "%s\n", name);
    put(rel, text);
}

static void blk(int u, int v)
{
    char rel[96];
    snprintf(rel, sizeof rel, "block/ubiblock%d_%d/dev", u, v);
    put(rel, "251:0\n");
}

static void fresh(void)
{
    snprintf(root, sizeof root, "/tmp/emos-ubicheck-XXXXXX");
    if (!mkdtemp(root)) {
        perror("mkdtemp");
        exit(2);
    }
    put("class/ubi/version", "1\n");
}

static void expect(const char *what, const char *want, int need_block,
                   int rc, int u, int v)
{
    int gu = -9, gv = -9;
    int got = ubi_volume(root, want, need_block, &gu, &gv);
    int ok = got == rc && (rc != 0 || (gu == u && gv == v));
    printf("%s  %s\n", ok ? "ok  " : "FAIL", what);
    if (!ok) {
        printf("      want rc=%d ubi%d_%d, got rc=%d ubi%d_%d\n",
               rc, u, v, got, gu, gv);
        fails++;
    }
}

static void stock(void)
{
    vol(0, 0, "persist");
    vol(1, 0, "system_a");
    vol(1, 1, "system_b");
    vol(1, 2, "cache");
    vol(1, 3, "userdata");
    put("class/ubi/ubi0/mtd_num", "16\n");
    put("class/ubi/ubi1/mtd_num", "17\n");
}

int main(void)
{
    fresh();
    stock();
    blk(1, 1);
    expect("03K9 on slot b: system is the volume with a block device",
           "system_", 1, 0, 1, 1);
    expect("03K9: userdata by name", "userdata", 0, 0, 1, 3);
    expect("03K9: persist is on the other UBI device", "persist", 0, 0, 0, 0);
    expect("a name that is only a prefix of another does not match",
           "system", 0, -1, 0, 0);
    expect("a volume that does not exist", "vendor", 0, -1, 0, 0);
    expect("userdata has no block device, and asking for one finds none",
           "userdata", 1, -1, 0, 0);

    fresh();
    stock();
    blk(1, 0);
    expect("slot a: the other system volume", "system_", 1, 0, 1, 0);

    fresh();
    stock();
    expect("no system volume has a block device: refuse", "system_", 1,
           -1, 0, 0);

    fresh();
    stock();
    blk(1, 0);
    blk(1, 1);
    expect("both system volumes have a block device: refuse", "system_", 1,
           -1, 0, 0);

    fresh();
    stock();
    vol(2, 0, "userdata");
    expect("two volumes called userdata: refuse", "userdata", 0, -1, 0, 0);

    fresh();
    vol(1, 0, "system_ab");
    blk(1, 0);
    vol(1, 1, "system_");
    blk(1, 1);
    expect("system_ab and a bare system_ are not slots", "system_", 1,
           -1, 0, 0);

    fresh();
    vol(10, 12, "userdata");
    put("class/ubi/ubi10_12x/name", "userdata\n");
    put("class/ubi/ubi10/name", "userdata\n");
    expect("two-digit numbers, and entries that are not volumes",
           "userdata", 0, 0, 10, 12);

    snprintf(root, sizeof root, "/tmp/emos-ubicheck-none");
    expect("no UBI in sysfs at all", "userdata", 0, -1, 0, 0);

    /* The doebrite is the donut's board to everything init decides by board,
     * and so is the crumpet — the same board without the clock. A crumpet that
     * fell through to biscuit would try biscuit's single WiFi module and never
     * join a network, silently. */
    int same = board_of("A30YDR2MK8HMRV") == BOARD_DONUT
            && board_of("A1RABVCI4QCIKC") == BOARD_DONUT
            && board_of("A32DOYMUN6DTXA") == BOARD_DONUT
            && board_of("A30YDR2MK8HMRVX") == BOARD_BISCUIT
            && board_of("A1RABVCI4QCIKCX") == BOARD_BISCUIT;
    printf("%s  the doebrite's and crumpet's idme types take the donut's branches\n",
           same ? "ok  " : "FAIL");
    fails += !same;

    if (fails) {
        printf("\n%d failed\n", fails);
        return 1;
    }
    printf("\nall passed\n");
    return 0;
}
