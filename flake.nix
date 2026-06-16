{
  description = "Heimdall — distributed node orchestration & health monitoring (Go control plane, node agent, and Discord bot)";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs?ref=nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    let
      # Overlay exposing `heimdall` so the NixOS module can pull it from pkgs.
      overlay = final: _prev: {
        heimdall = final.callPackage ./nix/package.nix { };
      };
    in
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs {
          inherit system;
          overlays = [ overlay ];
        };
      in
      {
        packages = {
          default = pkgs.heimdall;
          heimdall = pkgs.heimdall;
        };

        # `nix run .#control` / `.#agent` / `.#bot`; bare `nix run` starts the control plane.
        apps = {
          control = {
            type = "app";
            program = "${pkgs.heimdall}/bin/heimdall-control";
          };
          agent = {
            type = "app";
            program = "${pkgs.heimdall}/bin/heimdall-agent";
          };
          bot = {
            type = "app";
            program = "${pkgs.heimdall}/bin/heimdall-bot";
          };
          default = {
            type = "app";
            program = "${pkgs.heimdall}/bin/heimdall-control";
          };
        };

        # `nix develop` — full Go + sqlc + nix toolchain for development.
        devShells.default = pkgs.mkShell {
          packages = with pkgs; [
            go
            gopls
            gotools
            go-tools # staticcheck
            sqlc
            sqlite
            nixpkgs-fmt
          ];
        };

        formatter = pkgs.nixpkgs-fmt;
      })
    // {
      overlays.default = overlay;
      nixosModules.default = import ./nix/module.nix;
    };
}
