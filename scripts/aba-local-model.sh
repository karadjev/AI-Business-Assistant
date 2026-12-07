#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
install="$PWD/.local/aba009"
model="$install/Qwen3-4B-Q4_K_M.gguf"
runtime="$install/llama-b12897/llama-server"
printf '%s  %s\n' 7485fe6f11af29433bc51cab58009521f205840f5b4ae3a32fa7f92e8534fdf5 "$model" | shasum -a 256 -c
printf '%s\n' "$$" > "$install/model.pid"
exec "$runtime" --model "$model" --alias qwen3-4b-q4-k-m --host 127.0.0.1 --port 8080 \
  --jinja --reasoning off --n-gpu-layers 0 --threads 6 --ctx-size 4096 --parallel 1 --metrics --no-ui --cors-origins localhost --no-cors-credentials
