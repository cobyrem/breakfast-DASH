# LiTo image-to-3D prototype for Apple Silicon Macs

A thin launcher around Apple's [ml-lito](https://github.com/apple/ml-lito) project
(*LiTo: Surface Light Field Tokenization*, ICLR 2026). You give it one photo and it
generates a 3D object with view-dependent lighting and reflections, served through a
local web page.

This folder does not contain Apple's model code. The scripts clone the official repo
and use its own Mac path (pixi + MLX).

## Requirements

- Mac with Apple Silicon (M-series). Intel Macs are not supported.
- macOS with Xcode Command Line Tools (`xcode-select --install`).
- Roughly 20 GB free disk space for the environment and checkpoint.
- Expect slow generation. Apple's README reports about 160 seconds per object on an M4 Max,
  versus about 4.6 seconds on an H100. Smaller Macs will be slower.

## Use

```bash
cd lito-mac-prototype
./setup_mac.sh      # one time: clones ml-lito and builds its environment
./run_demo.sh       # starts the demo at http://localhost:8000
```

Open http://localhost:8000, upload an image, and generate. The first run compiles the model
(MLX), so the first generation takes longer. Pass a different port as the first argument,
e.g. `./run_demo.sh 7860`.

## Limits

- The Mac path supports the interactive image-to-3D demo only. Training and the tokenizer
  notebook need Linux with an NVIDIA GPU.
- Model weights are under Apple's research license (`LICENSE_MODEL` in ml-lito). The license
  covers research use, so check it before any other use.

## Status

This was written on a Linux box without a Mac, so the Mac steps have not been run.
Confirm the first run on your machine. If `setup_mac.sh` fails, the cause is most likely
in Apple's `env/setup_mac.sh` or in the pixi install, not in these wrappers.
