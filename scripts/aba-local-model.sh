#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
install="$PWD/.local/aba009"
model="$install/Qwen3-4B-Q4_K_M.gguf"
runtime="$install/llama-b12897/llama-server"
model_sha=7485fe6f11af29433bc51cab58009521f205840f5b4ae3a32fa7f92e8534fdf5
alias=qwen3-4b-q4-k-m
port=8080
threads=6
context=4096
cache_ram=8192
case "${1:-qwen3-4b}" in
  qwen3-4b) ;;
  qwen3-1.7b)
    install="$PWD/.local/aba-commercial-llm"
    model="$install/Qwen3-1.7B-Q8_0.gguf"
    model_sha=061b54daade076b5d3362dac252678d17da8c68f07560be70818cace6590cb1a
    alias=qwen3-1.7b-q8-0
    port=18081
    threads=2
    context=2048
    cache_ram=0
    ;;
  *) printf 'Usage: %s [qwen3-4b|qwen3-1.7b]\n' "$0" >&2; exit 2 ;;
esac
printf '%s  %s\n' "$model_sha" "$model" | shasum -a 256 -c
printf '%s\n' "$$" > "$install/model.pid"
exec "$runtime" --model "$model" --alias "$alias" --host 127.0.0.1 --port "$port" \
  --jinja --reasoning off --n-gpu-layers 0 --threads "$threads" --threads-batch "$threads" \
  --ctx-size "$context" --parallel 1 --cache-ram "$cache_ram" --no-context-shift --metrics --no-ui --cors-origins localhost --no-cors-credentials
