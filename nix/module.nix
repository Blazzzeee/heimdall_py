# NixOS module for Heimdall. Enable any combination of the control plane, node
# agent, and Discord bot as hardened systemd services — no containers involved.
#
# Secrets (INFRA_API_KEY, DISCORD_TOKEN) are supplied out-of-store via an
# EnvironmentFile, e.g.:
#
#   services.heimdall = {
#     environmentFile = "/etc/heimdall.env";   # INFRA_API_KEY=...\nDISCORD_TOKEN=...
#     control.enable = true;
#     agent = { enable = true; controlUrl = "http://localhost:8000"; };
#     bot.enable = true;
#   };
{ config, lib, pkgs, ... }:

let
  cfg = config.services.heimdall;

  commonService = extraEnv: {
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      EnvironmentFile = cfg.environmentFile;
      Restart = "on-failure";
      RestartSec = 2;
      DynamicUser = true;
      # Hardening (the agent loosens this below since it must exec nix).
      NoNewPrivileges = true;
      ProtectSystem = "strict";
      ProtectHome = true;
      PrivateTmp = true;
    } // extraEnv;
  };
in
{
  options.services.heimdall = {
    package = lib.mkOption {
      type = lib.types.package;
      default = pkgs.heimdall;
      defaultText = lib.literalExpression "pkgs.heimdall";
      description = "The Heimdall package providing the three binaries.";
    };

    environmentFile = lib.mkOption {
      type = lib.types.path;
      description = "Path to an EnvironmentFile holding secrets (INFRA_API_KEY, and DISCORD_TOKEN for the bot).";
    };

    control = {
      enable = lib.mkEnableOption "the Heimdall control plane";
      port = lib.mkOption {
        type = lib.types.port;
        default = 8000;
        description = "Control plane HTTP port.";
      };
      dbPath = lib.mkOption {
        type = lib.types.str;
        default = "/var/lib/heimdall/heimdall.db";
        description = "SQLite database path.";
      };
    };

    agent = {
      enable = lib.mkEnableOption "the Heimdall node agent";
      port = lib.mkOption {
        type = lib.types.port;
        default = 8001;
        description = "Agent HTTP port.";
      };
      controlUrl = lib.mkOption {
        type = lib.types.str;
        default = "http://localhost:8000";
        description = "Control plane base URL the agent posts webhooks to.";
      };
    };

    bot = {
      enable = lib.mkEnableOption "the Heimdall Discord bot";
      apiUrl = lib.mkOption {
        type = lib.types.str;
        default = "http://localhost:8000";
        description = "Control plane base URL the bot calls.";
      };
    };
  };

  config = lib.mkMerge [
    (lib.mkIf cfg.control.enable {
      systemd.services.heimdall-control = lib.recursiveUpdate (commonService {
        StateDirectory = "heimdall";
        ExecStart = lib.getExe' cfg.package "heimdall-control";
        Environment = [
          "HEIMDALL_API_PORT=${toString cfg.control.port}"
          "HEIMDALL_DB=${cfg.control.dbPath}"
        ];
      }) { description = "Heimdall control plane"; };
    })

    (lib.mkIf cfg.agent.enable {
      systemd.services.heimdall-agent = lib.recursiveUpdate (commonService {
        StateDirectory = "heimdall-agent";
        ExecStart = lib.getExe' cfg.package "heimdall-agent";
        Environment = [
          "HEIMDALL_AGENT_PORT=${toString cfg.agent.port}"
          "INFRA_API_URL=${cfg.agent.controlUrl}"
          "HEIMDALL_STATE_FILE=/var/lib/heimdall-agent/state.json"
          "HEIMDALL_LOG_DIR=/var/lib/heimdall-agent/logs"
        ];
        # The agent execs `nix run`; it needs nix on PATH and access to the daemon.
        ProtectSystem = "no";
        ProtectHome = lib.mkForce false;
      }) {
        description = "Heimdall node agent";
        path = [ pkgs.nix pkgs.git pkgs.coreutils ];
      };
    })

    (lib.mkIf cfg.bot.enable {
      systemd.services.heimdall-bot = lib.recursiveUpdate (commonService {
        StateDirectory = "heimdall-bot";
        ExecStart = lib.getExe' cfg.package "heimdall-bot";
        Environment = [
          "INFRA_API_URL=${cfg.bot.apiUrl}"
          "HEIMDALL_BOT_STATE_DIR=/var/lib/heimdall-bot"
        ];
      }) { description = "Heimdall Discord bot"; };
    })
  ];
}
