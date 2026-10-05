#!/usr/bin/env bash
set -euo pipefail

result_file=${1:?pass a results file}
head_module=${2:?pass the HEAD module}
after_module=${3:?pass the updated module}
runner=${4:?pass run.mjs}
sizes=${5:-"1000 10000 100000"}
modes=${6:-"sum map filter"}
: > "$result_file"
for size in $sizes; do
  for mode in $modes; do
    for trial in 1 2 3 4 5 6 7 8 9; do
      printf 'size=%s mode=%s trial=%s\n' "$size" "$mode" "$trial" >> "$result_file"
      uptime >> "$result_file"
      printf 'HEAD ' >> "$result_file"
      if node "$runner" "$head_module" "$size" "$mode" >> "$result_file" 2>&1; then
        :
      else
        status=$?
        printf 'FAIL exit=%s\n' "$status" >> "$result_file"
      fi
      printf 'AFTER ' >> "$result_file"
      if node "$runner" "$after_module" "$size" "$mode" >> "$result_file" 2>&1; then
        :
      else
        status=$?
        printf 'FAIL exit=%s\n' "$status" >> "$result_file"
      fi
    done
  done
done
