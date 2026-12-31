param([string]$Sdk=".local/android-lab/sdk")
$ErrorActionPreference="Stop"
$tools="$Sdk/build-tools/36.0.0"
$platform="$Sdk/platforms/android-36/android.jar"
$temp=".local/android-lab/testpicker"
New-Item -Type Directory -Path "$temp/classes" -Force | Out-Null
New-Item -Type Directory -Path "$temp/dex" -Force | Out-Null
javac -encoding UTF-8 -source 8 -target 8 -Xlint:-options -bootclasspath "$tools/core-lambda-stubs.jar;$platform" -d "$temp/classes" android/app/src/main/java/io/rhyaxon/mobile/AttachmentPicker.java android/test/PickerSmoke.java
if($LASTEXITCODE){exit 1}
jar cf "$temp/smoke.jar" -C "$temp/classes" .
java -cp "$tools/lib/d8.jar" com.android.tools.r8.D8 --release --min-api 29 --lib $platform --output "$temp/dex" "$temp/smoke.jar"
if($LASTEXITCODE){exit 1}
$lab="/data/local/tmp/rhyaxon-selector-"+[guid]::NewGuid().ToString("N")
adb shell mkdir $lab
if($LASTEXITCODE){exit 1}
try {
 adb push "$temp/dex/classes.dex" "$lab/classes.dex"
 adb shell "cd $lab && chmod 444 classes.dex && CLASSPATH=$lab/classes.dex app_process /system/bin io.rhyaxon.mobile.PickerSmoke"
 if($LASTEXITCODE){exit 1}
}finally{
 if($lab -match '^/data/local/tmp/rhyaxon-selector-[0-9a-f]{32}$'){adb shell rm -f "$lab/classes.dex" "$lab/sample" "$lab/example.pdf" "$lab/example.pdf.0" "$lab/example.pdf.1"; adb shell rmdir $lab}
}
