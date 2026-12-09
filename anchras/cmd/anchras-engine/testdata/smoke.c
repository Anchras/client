// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

// smoke links libanchrasengine.a through its public header and checks the C
// API's contract without a TUN device: build.sh runs it on every build.
#include <stdio.h>
#include <string.h>

#include "AnchrasEngine.h"

static int32_t settings(void *ctx, const char *json) { return 0; }

static int expect_error(const char *what, char *err) {
	if (err == NULL) {
		fprintf(stderr, "FAIL: %s succeeded; want an error\n", what);
		return 1;
	}
	printf("ok: %s: %s\n", what, err);
	AnchrasEngineFreeString(err);
	return 0;
}

int main(void) {
	int failed = 0;
	char *v = AnchrasEngineVersion();
	if (v == NULL || strlen(v) == 0) {
		fprintf(stderr, "FAIL: empty version\n");
		return 1;
	}
	printf("ok: version %s\n", v);
	AnchrasEngineFreeString(v);

	failed |= expect_error("start without a TUN fd",
		AnchrasEngineStart("{\"socketPath\":\"/tmp/x.sock\",\"stateDir\":\"/tmp/x\"}", -1, settings, NULL, NULL));
	failed |= expect_error("start without a settings callback",
		AnchrasEngineStart("{}", 0, NULL, NULL, NULL));
	char *err = AnchrasEngineStop();
	if (err != NULL) {
		fprintf(stderr, "FAIL: stop with nothing running: %s\n", err);
		failed = 1;
	} else {
		printf("ok: stop with nothing running\n");
	}
	return failed;
}
