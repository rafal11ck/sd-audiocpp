self:
{
  config,
  lib,
  pkgs,
  utils,
  ...
}:
let
  cfg = config.services.sd-audiocpp;
  speechd = config.services.speechd.package;
  modules = pkgs.symlinkJoin {
    name = "speech-dispatcher-modules";
    paths = [
      "${speechd}/libexec/speech-dispatcher-modules"
      "${cfg.package}/libexec/speech-dispatcher-modules"
    ];
  };
  socket = "%t/audiocpp/server.sock";
in
{
  options.services.sd-audiocpp = {
    enable = lib.mkEnableOption "the sd_audiocpp Speech Dispatcher output module for all users";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "sd-audiocpp.packages.\${system}.default";
      description = "The sd-audiocpp package.";
    };

    audiocppServer = {
      enable = lib.mkEnableOption "a per-user audio.cpp server on 127.0.0.1:8080 that starts on the first connection and stops after five idle minutes";

      package = lib.mkOption {
        type = lib.types.package;
        example = lib.literalExpression "audiocpp.packages.\${system}.vulkan";
        description = "The audio.cpp package that provides audiocpp_server.";
      };

      extraArgs = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        example = [
          "--backend"
          "vulkan"
        ];
        description = "Extra arguments for audiocpp_server, such as the GPU backend.";
      };
    };
  };

  config = lib.mkIf cfg.enable (
    lib.mkMerge [
      {
        services.speechd.enable = true;
        systemd.user.services.speech-dispatcher.serviceConfig.ExecStart = [
          ""
          "${speechd}/bin/speech-dispatcher -s -t 0 -m ${modules}"
        ];
      }

      (lib.mkIf cfg.audiocppServer.enable {
        systemd.user.sockets.audiocpp-proxy = {
          description = "audio.cpp speech server socket";
          wantedBy = [ "sockets.target" ];
          listenStreams = [ "127.0.0.1:8080" ];
        };

        systemd.user.services.audiocpp-proxy = {
          description = "audio.cpp speech server proxy";
          requires = [ "audiocpp.service" ];
          after = [ "audiocpp.service" ];
          serviceConfig = {
            Type = "notify";
            ExecStart = "${config.systemd.package}/lib/systemd/systemd-socket-proxyd --exit-idle-time=5min ${socket}";
          };
        };

        systemd.user.services.audiocpp = {
          description = "audio.cpp speech server";
          unitConfig.StopWhenUnneeded = true;
          serviceConfig = {
            RuntimeDirectory = "audiocpp";
            ExecStart = "${lib.getExe' cfg.audiocppServer.package "audiocpp_server"} --ui --ui-management --models-root %D/audiocpp --idle-unload-ms 300000 --host unix:${socket} ${utils.escapeSystemdExecArgs cfg.audiocppServer.extraArgs}";
            ExecStartPost = "${lib.getExe pkgs.curl} -sSf -o /dev/null --retry 60 --retry-delay 1 --retry-all-errors --unix-socket ${socket} http://localhost/health";
          };
        };
      })
    ]
  );
}
