# Build-time mirror of emos/doebrite/bootchain, so the controller image (its
# Docker build context is controller/, which cannot reach ../emos) carries the
# bootchain it needs to wrap an emOS image for doebrite's locked LK.
#
# The canonical copy and its provenance (Devily0204's echo-mt8167-installer,
# used with permission and credit) live in emos/doebrite/bootchain. These files
# are kept byte-identical by tests/test_doebrite_bootchain_mirror.py; edit the
# canonical copy and re-run that mirror, never this one by hand.
