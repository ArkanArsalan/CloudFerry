# COPR "Make srpm" SCM method (docs/RELEASE.md). COPR runs, from a clone of the repo:
#   make -f .copr/Makefile srpm outdir=<dir> spec=<spec>
# The srpm stage has network, so the tarball step may run go mod vendor and npm ci.
# Project setting "Additional packages for the SRPM build": git golang nodejs npm rpm-build tar gzip
ROOT := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))/..)
outdir ?= $(ROOT)/dist/srpm

.PHONY: srpm
srpm:
	$(MAKE) -C $(ROOT) srpm outdir=$(abspath $(outdir))
