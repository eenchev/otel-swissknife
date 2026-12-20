#!/usr/bin/env bash
# Runs `otel-swissknife contract` for the GitHub Action (action.yml) with
# the INPUT_* variables. It writes the Markdown result to the job summary
# and the text result to the log. It sets the exit-code output.
set -uo pipefail
args=()
while IFS= read -r c; do
  [ -n "$c" ] && args+=(-contract "$c")
done <<< "$INPUT_CONTRACT"
[ -n "${INPUT_BASELINE:-}" ] && args+=(-baseline "$INPUT_BASELINE")
[ "${INPUT_STRICT:-false}" = true ] && args+=(-strict)
summary=${GITHUB_STEP_SUMMARY:-/dev/null}
md="${RUNNER_TEMP:-/tmp}/otel-swissknife-contract.md"
args+=(-report "markdown:$md")
[ -n "${INPUT_SARIF:-}" ] && args+=(-report "sarif:$INPUT_SARIF")
[ -n "${INPUT_JUNIT:-}" ] && args+=(-report "junit:$INPUT_JUNIT")
[ -n "${INPUT_JSON:-}" ] && args+=(-report "json:$INPUT_JSON")
if [ -n "${INPUT_RUN:-}" ]; then
  [ -n "${INPUT_PROTOCOL:-}" ] && args+=(-protocol "$INPUT_PROTOCOL")
  [ -n "${INPUT_DURATION:-}" ] && args+=(-duration "$INPUT_DURATION")
  otel-swissknife contract run "${args[@]}" -- bash -c "$INPUT_RUN"
  code=$?
else
  files=()
  while IFS= read -r line; do
    # Unquoted on purpose: a line can be a shell glob.
    # shellcheck disable=SC2206
    [ -n "$line" ] && files+=($line)
  done <<< "${INPUT_INPUTS:-}"
  otel-swissknife contract check "${args[@]}" "${files[@]}"
  code=$?
fi
[ -f "$md" ] && cat "$md" >> "$summary"
echo "exit-code=$code" >> "${GITHUB_OUTPUT:-/dev/null}"
exit "$code"
