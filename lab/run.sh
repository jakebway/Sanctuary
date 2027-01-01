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
k DPAD_CENTER; sleep 7; shot 07-playing; sleep 3; shot 08-hidden
k DPAD_RIGHT; shot 09-jump; k DPAD_RIGHT DPAD_RIGHT; sleep 3; shot 10-jumped
k DPAD_DOWN DPAD_RIGHT DPAD_RIGHT DPAD_RIGHT; shot 11-buttons; k DPAD_CENTER; sleep 1; shot 12-menu
k BACK; sleep 1; shot 13-closedmenu
pkill -f sanctuary-dev; sleep 9; shot 14-serveroff; (./sanctuary-dev library testing123 >/dev/null 2>&1 &); sleep 2
k BACK BACK; sleep 3; shot 15-back
# each film by name
play(){ k MOVE_HOME; adb shell input keyevent BACK; sleep 2; adb shell am force-stop sanctuary.tv; adb shell am start -W -n sanctuary.tv/.Main >/dev/null; sleep 4; k DPAD_UP; adb shell input text "$1"; sleep 2; k BACK; sleep 1; shot $2-search; k DPAD_DOWN; k DPAD_CENTER; sleep 1; shot $2-details; k DPAD_CENTER; sleep 7; shot $2-a; }
play matrix 20; k MENU; sleep 2; shot 21-menu; k DPAD_DOWN DPAD_DOWN DPAD_DOWN DPAD_DOWN DPAD_CENTER; sleep 4; shot 22-chosen; k DPAD_UP DPAD_UP; for i in 1 2 3 4 5 6 7 8; do k DPAD_DOWN; done; shot 23-look; k DPAD_RIGHT DPAD_RIGHT; shot 24-size; k BACK BACK; sleep 2; shot 25-words
play nocues 30; k DPAD_RIGHT DPAD_RIGHT DPAD_RIGHT; sleep 6; shot 31-jumped
play lighter 40; sleep 9; shot 41
play song 50; shot 51
play matrix 60; k MENU; sleep 1; for i in 1 2 3 4 5 6; do k DPAD_DOWN; done; k DPAD_CENTER; sleep 8; shot 61-online
adb logcat -d > $O/log.txt; grep -E "AndroidRuntime|sanctuary.tv.*(E|FATAL)" $O/log.txt | head -40
