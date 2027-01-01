set -x; O=$PWD/out; mkdir -p $O; A=http://10.0.2.2:8765
shot(){ adb exec-out screencap -p > $O/$1.png; }
k(){ for c in "$@"; do adb shell input keyevent $c; sleep 0.7; done; }
adb logcat -c
adb install -r TV/build/outputs/apk/release/SanctuaryTV-release.apk
adb shell cmd package query-activities --brief -a android.intent.action.MAIN -c android.intent.category.LEANBACK_LAUNCHER | grep sanctuary
adb shell am start -W -n sanctuary.tv/.Main; sleep 6; shot 01-connect
adb forward tcp:9000 tcp:8899
URL=$(python3 -c "
import cv2;i=cv2.imread('$O/01-connect.png');print(cv2.QRCodeDetector().detectAndDecode(i)[0])"); echo "QR=$URL"
P=/${URL##*/}
curl -s localhost:9000/nope | grep -o '<h1>.*</h1>'
curl -s localhost:9000$P | head -c 300
curl -s localhost:9000$P --data-urlencode "address=$A" --data-urlencode password=wrong | grep -o 'role="alert">[^<]*'
curl -s localhost:9000$P --data-urlencode "address=$A" --data-urlencode password=testing123 | grep -o '<h1>.*</p>'
sleep 6; shot 02-home
k DPAD_DOWN; shot 03-strip; k DPAD_RIGHT DPAD_RIGHT; shot 04-right
k DPAD_DOWN DPAD_DOWN; shot 05-down; k DPAD_CENTER; sleep 2; shot 06-details
for i in $(adb shell ime list -s | tr -d '\r'); do adb shell ime disable $i; done
k DPAD_CENTER; sleep 20; pkill -f sanctuary-dev; k BACK BACK; sleep 4; shot 72-off-again; (nohup ./sanctuary-dev library testing123 >/dev/null 2>&1 &); sleep 10; shot 73-on-again
adb shell am force-stop sanctuary.tv; adb shell am start -W -n sanctuary.tv/.Main; sleep 7; shot 90-update; k DPAD_UP DPAD_RIGHT; shot 91; k DPAD_CENTER; sleep 9; shot 92-install
adb shell am force-stop sanctuary.tv; adb shell am start -W -n sanctuary.tv/.Main; sleep 6; k DPAD_UP DPAD_RIGHT DPAD_RIGHT DPAD_CENTER; sleep 2; shot 79; k DPAD_DOWN DPAD_UP MOVE_END; for i in $(seq 30); do adb shell input keyevent DEL; done; adb shell input text http://10.0.2.2:8765; k DPAD_DOWN; adb shell input text wrong; k DPAD_DOWN DPAD_CENTER; sleep 4; shot 80-wrong; k DPAD_UP MOVE_END DEL DEL DEL DEL DEL; adb shell input text testing123; k DPAD_DOWN DPAD_CENTER; sleep 5; shot 81-in
adb logcat -d > $O/log.txt
