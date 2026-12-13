#!/bin/bash
# 枠（slot）の試験用: --started のファイルを作り、--release のファイルが現れるまで待って 0 で終わる。
# 待ちの上限（約 10 分）は、試験が落ちたときに残り続けないためだけのもの。
started="" release=""
while [ $# -gt 0 ]; do
  case "$1" in
    --started) started="$2"; shift 2 ;;
    --release) release="$2"; shift 2 ;;
    *) shift ;;
  esac
done
: > "$started"
i=0
while [ ! -e "$release" ] && [ "$i" -lt 12000 ]; do
  sleep 0.05
  i=$((i + 1))
done
[ -e "$release" ]
