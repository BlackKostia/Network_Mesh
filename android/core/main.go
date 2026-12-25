//go:build android && cgo

// The Go part of the Android app: a library with a few functions for the
// Kotlin side, see Core.kt. Texts travel as UTF-8 bytes.
package main

//go:debug madvdontneed=1

/*
#cgo LDFLAGS: -llog -Wl,-z,max-page-size=16384
#include <jni.h>
#include <stdlib.h>

static jbyteArray toJava(JNIEnv *env, const void *b, int n) {
	jbyteArray a = (*env)->NewByteArray(env, n);
	if (a != NULL) (*env)->SetByteArrayRegion(env, a, 0, n, b);
	return a;
}
static int length(JNIEnv *env, jbyteArray a) { return (*env)->GetArrayLength(env, a); }
static void fromJava(JNIEnv *env, jbyteArray a, int n, void *b) { (*env)->GetByteArrayRegion(env, a, 0, n, b); }
*/
import "C"

import (
	"encoding/json"
	"log"
	"os"
	"runtime/debug"
	"sync"
	"time"
	"unsafe"

	"network-mesh/internal/pocket"
)

func main() {}

var (
	once sync.Once
	m    *pocket.Manager
	bad  string // why there is no manager
)

func text(env *C.JNIEnv, a C.jbyteArray) string {
	n := C.length(env, a)
	if n == 0 {
		return ""
	}
	b := make([]byte, int(n))
	C.fromJava(env, a, n, unsafe.Pointer(&b[0]))
	return string(b)
}

func give(env *C.JNIEnv, s string) C.jbyteArray {
	b := append([]byte(s), 0) // never empty, so that it has an address
	return C.toJava(env, unsafe.Pointer(&b[0]), C.int(len(b)-1))
}

//export Java_io_github_blackkostia_networkmesh_Core_start
func Java_io_github_blackkostia_networkmesh_Core_start(env *C.JNIEnv, _ C.jobject, dir, zone C.jbyteArray) C.jbyteArray {
	home, tz := text(env, dir), text(env, zone)
	once.Do(func() {
		os.Setenv("HOME", home)
		os.Setenv("TMPDIR", home)
		log.SetOutput(os.Stderr)
		if l, err := time.LoadLocation(tz); err == nil {
			time.Local = l
		}
		// A phone ends programs that take much memory in the background.
		debug.SetGCPercent(50)
		debug.SetMemoryLimit(300 << 20)
		var err error
		if m, err = pocket.New(home); err != nil {
			bad = err.Error()
		}
	})
	return give(env, bad)
}

//export Java_io_github_blackkostia_networkmesh_Core_call
func Java_io_github_blackkostia_networkmesh_Core_call(env *C.JNIEnv, _ C.jobject, method, args C.jbyteArray) C.jbyteArray {
	if m == nil {
		b, _ := json.Marshal(map[string]any{"error": pocket.Error{Code: "settings", Detail: bad}})
		return give(env, string(b))
	}
	return give(env, m.Call(text(env, method), text(env, args)))
}

// plan waits until the VPN has to be another one than the one with number gen.
//
//export Java_io_github_blackkostia_networkmesh_Core_plan
func Java_io_github_blackkostia_networkmesh_Core_plan(env *C.JNIEnv, _ C.jobject, gen C.jint) C.jbyteArray {
	if m == nil {
		return give(env, "{}")
	}
	p, _ := m.WaitPlan(int(gen))
	b, _ := json.Marshal(p)
	return give(env, string(b))
}

// tun takes over the descriptor of the VPN, or -1 when there is none any more.
//
//export Java_io_github_blackkostia_networkmesh_Core_tun
func Java_io_github_blackkostia_networkmesh_Core_tun(_ *C.JNIEnv, _ C.jobject, fd C.jint) {
	if m == nil {
		return
	}
	if fd < 0 {
		m.SetTUN(nil)
		return
	}
	m.SetTUN(os.NewFile(uintptr(fd), "tun")) // Android opens it non-blocking
}
