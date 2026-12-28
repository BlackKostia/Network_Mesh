#!/bin/bash
# Builds of the app that differ in one thing each, and the published ones.
set -eu
out=$(mkdir -p "$1" && cd "$1" && pwd); w=$(mktemp -d)
for v in 0.20.0 0.24.0 0.25.0 0.26.1 0.27.0; do gh release download v$v -p "*-android-arm64.apk" -O $out/published-$v.apk; done
keytool -genkeypair -keystore $w/k -storepass android -alias k -dname CN=Lab -keyalg RSA -keysize 4096 -validity 9999 2>/dev/null
tools=$(ls -d $ANDROID_HOME/build-tools/* | sort -V | tail -1)
make() { # name ref engine sed-expression
  mkdir $w/$1; git archive $2 | tar x -C $w/$1; cd $w/$1/android
  mkdir -p app/src/main/jniLibs/arm64-v8a; unzip -p $out/published-$3.apk lib/arm64-v8a/libmesh.so > app/src/main/jniLibs/arm64-v8a/libmesh.so
  sed -i 's/applicationId = "[^"]*/&'$LAB'/' app/build.gradle.kts
  [ -z "$4" ] || sed -i -E "$4" app/src/main/AndroidManifest.xml
  ./gradlew -q -PappVersion=${VER:-0.27.0} assembleRelease
  $tools/apksigner sign --ks $w/k --ks-pass pass:android --v4-signing-enabled false --out $out/$1.apk app/build/outputs/apk/release/app-arm64-v8a-release-unsigned.apk
  echo "$1: $($tools/aapt2 dump permissions $out/$1.apk | grep -oE 'permission\.[A-Z_]+' | sed 's/permission.//' | tr '\n' ' ')"; cd - > /dev/null
}
rm $out/published-0.2[045]*
for v in 0.26.1 0.27.0; do gh release download v$v -p "*-android-arm32.apk" -O $out/published-$v-arm32.apk; done
LAB=.lab make A-lab v0.27.0 0.27.0 ''
LAB= make A-same-id v0.27.0 0.27.0 ''
LAB= VER=0.27.5 make A-same-id-0.27.5 v0.27.0 0.27.0 ''
LAB= VER=0.28.0 make B-same-id-0.28.0 HEAD 0.27.0 ''
LAB= VER=0.28.0 make H-same-id-0.28.0-with-install HEAD 0.27.0 's#(.*)<uses-feature android:name="android.hardware.camera"#<uses-permission android:name="android.permission.REQUEST_INSTALL_PACKAGES" /><uses-permission android:name="android.permission.UPDATE_PACKAGES_WITHOUT_USER_ACTION" />&#'
ls -l $out
