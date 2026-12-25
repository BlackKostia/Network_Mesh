//go:build zerotier && cgo

// Calls between Go and the C interface of ZeroTier. Handles travel as numbers.
#include <stdbool.h>
#include <stdint.h>
#include <string.h>
#include <ZeroTierOne.h>
#include "_cgo_export.h"

static void put(ZT_Node *n, void *u, void *t, enum ZT_StateObjectType kind, const uint64_t id[2], const void *b, int size) {
	nmGoPut((uintptr_t)u, kind, (uint64_t *)id, (void *)b, size);
}
static int get(ZT_Node *n, void *u, void *t, enum ZT_StateObjectType kind, const uint64_t id[2], void *b, unsigned int size) {
	return nmGoGet((uintptr_t)u, kind, (uint64_t *)id, b, size);
}
static int sendPacket(ZT_Node *n, void *u, void *t, int64_t sock, const struct sockaddr_storage *to, const void *b, unsigned int size, unsigned int ttl) {
	return nmGoSend((uintptr_t)u, sock, (struct sockaddr_storage *)to, (void *)b, size);
}
static void frame(ZT_Node *n, void *u, void *t, uint64_t id, void **p, uint64_t src, uint64_t dst, unsigned int type, unsigned int vlan, const void *b, unsigned int size) {
	nmGoFrame((uintptr_t)u, id, src, dst, type, (void *)b, size);
}
static int config(ZT_Node *n, void *u, void *t, uint64_t id, void **p, enum ZT_VirtualNetworkConfigOperation op, const ZT_VirtualNetworkConfig *c) {
	nmGoConfig((uintptr_t)u, id, op, (ZT_VirtualNetworkConfig *)c);
	return 0;
}
static void event(ZT_Node *n, void *u, void *t, enum ZT_Event e, const void *b) {
	nmGoEvent((uintptr_t)u, e);
}

int nmNew(void **node, uintptr_t handle, int64_t now) {
	struct ZT_Node_Callbacks cb;
	struct ZT_Node_Config conf;
	memset(&cb, 0, sizeof(cb));
	memset(&conf, 0, sizeof(conf));
	conf.lowBandwidthMode = 1; // fewer packets while nothing happens, for the battery
	cb.statePutFunction = put;
	cb.stateGetFunction = get;
	cb.wirePacketSendFunction = sendPacket;
	cb.virtualNetworkFrameFunction = frame;
	cb.virtualNetworkConfigFunction = config;
	cb.eventCallback = event;
	return ZT_Node_new(node, &conf, (void *)handle, NULL, &cb, now);
}
int nmPacket(ZT_Node *node, int64_t now, int64_t sock, const struct sockaddr_storage *from, const void *b, unsigned int n, int64_t *next) {
	volatile int64_t v = *next;
	int r = ZT_Node_processWirePacket(node, NULL, now, sock, from, b, n, &v);
	*next = v;
	return r;
}
int nmFrame(ZT_Node *node, int64_t now, uint64_t nwid, uint64_t src, uint64_t dst, unsigned int type, const void *b, unsigned int n, int64_t *next) {
	volatile int64_t v = *next;
	int r = ZT_Node_processVirtualNetworkFrame(node, NULL, now, nwid, src, dst, type, 0, b, n, &v);
	*next = v;
	return r;
}
int nmTasks(ZT_Node *node, int64_t now, int64_t *next) {
	volatile int64_t v = 0;
	int r = ZT_Node_processBackgroundTasks(node, NULL, now, &v);
	*next = v;
	return r;
}
