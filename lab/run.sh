set -x; O=$PWD/out; mkdir -p $O; A=http://10.0.2.2:8766
shot(){ adb exec-out screencap -p > $O/$1.png; }
k(){ for c in "$@"; do adb shell input keyevent $c; sleep 0.6; done; }
(python3 lab/slow.py &)
for v in new; do
adb uninstall sanctuary.tv; adb install $v.apk; adb logcat -c
adb shell am start -W -n sanctuary.tv/.Main; sleep 5
for i in $(adb shell ime list -s | tr -d '\r'); do adb shell ime disable $i; done
adb forward tcp:9000 tcp:8899; adb exec-out screencap -p > q.png
P=/$(python3 -c "import cv2;print(cv2.QRCodeDetector().detectAndDecode(cv2.imread('q.png'))[0].split('/')[-1])")
curl -s localhost:9000$P --data-urlencode "address=$A" --data-urlencode password=testing123 | grep -o '<h1>.*</p>'; sleep 4
for f in filmmkv filmmp vertical; do
 adb shell am force-stop sanctuary.tv; adb shell am start -W -n sanctuary.tv/.Main >/dev/null; sleep 4; [ $f = vertical ] && shot $v-start
 k DPAD_UP; adb shell input text $f; sleep 1; k DPAD_DOWN DPAD_CENTER; sleep 1
 adb shell log -t Sanctuary "PRESS $v $f"; k DPAD_CENTER; for s in 1 2 3 4; do shot $v-$f-$s; sleep 1.2; done
 sleep 25; shot $v-$f-late; adb shell dumpsys meminfo sanctuary.tv | grep -E "TOTAL:|TOTAL  |Java Heap"; k DPAD_RIGHT DPAD_RIGHT DPAD_RIGHT DPAD_RIGHT; adb shell log -t Sanctuary JUMPED; sleep 5; shot $v-$f-jump; k BACK BACK; sleep 1
done
adb logcat -d -v time | grep -E " [IE]/(Sanctuary|AndroidRuntime)|Skipped|ANR" | tee $O/$v.txt
done
adb shell am start -W -n sanctuary.tv/.Main; sleep 4; k DPAD_CENTER; sleep 7; adb shell am crash sanctuary.tv; sleep 2; k BACK HOME; adb shell am force-stop sanctuary.tv; adb shell am start -W -n sanctuary.tv/.Main; sleep 5; shot 95-accident; k DPAD_CENTER; sleep 2; shot 96-after
adb shell am force-stop sanctuary.tv; adb logcat -d > $O/log.txt
