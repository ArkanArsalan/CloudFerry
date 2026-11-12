#!/bin/bash
# Scenario B: first link with --resync when both sides already have files
SPIKE=${1:?spike dir}; source "$(dirname "$0")/lib.sh"
for mode in "" path1 path2 newer older larger smaller; do
  echo; echo "################ resync-mode=${mode:-<plain --resync>}"
  fresh 2; seed_both
  if [ -z "$mode" ]; then bs --resync; else bs --resync --resync-mode $mode; fi
  trees
  echo "--- follow-up normal run:"; bs | grep -vE "Setting|Comparison|^info \| (\{|Bisyncing)" | tail -8
done
