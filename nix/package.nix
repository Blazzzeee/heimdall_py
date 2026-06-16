# Builds the three Heimdall binaries (control plane, node agent, Discord bot)
# from this Go module. Pure-Go (CGO disabled): the SQLite driver is
# modernc.org/sqlite, so no C toolchain is needed at build or run time.
{ lib, buildGoModule }:

buildGoModule {
  pname = "heimdall";
  version = "0.2.0";

  src = lib.cleanSource ./..;

  # Computed from go.mod/go.sum. Update when dependencies change:
  #   nix build .#heimdall  (the error prints the expected hash)
  vendorHash = "sha256-qeQNEOF1IingNj06mkVU4mbBKu9Hb9VbAhiatETFPsI=";

  subPackages = [
    "cmd/heimdall-control"
    "cmd/heimdall-agent"
    "cmd/heimdall-bot"
  ];

  env.CGO_ENABLED = "0";
  ldflags = [ "-s" "-w" ];

  meta = {
    description = "Distributed node orchestration & health monitoring: control plane, node agent, and Discord ChatOps bot";
    mainProgram = "heimdall-control";
    platforms = lib.platforms.linux;
  };
}
