{
  description = "ytgo nix flake";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-parts.url = "github:hercules-ci/flake-parts";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    inputs@{
      self,
      nixpkgs,
      flake-parts,
      flake-utils,
      ...
    }:
    flake-parts.lib.mkFlake { inherit inputs; } {
      systems = flake-utils.lib.defaultSystems;

      flake.homeModules.default =
        {
          config,
          lib,
          pkgs,
          ...
        }:
        let
          cfg = config.programs.ytgo;
          jsonFormat = pkgs.formats.json { };
          configDir =
            if pkgs.stdenv.hostPlatform.isDarwin then
              "${config.home.homeDirectory}/Library/Application Support"
            else
              config.xdg.configHome;
        in
        {
          options.programs.ytgo = {
            enable = lib.mkEnableOption "ytgo";

            package = lib.mkOption {
              type = lib.types.package;
              default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
              defaultText = lib.literalExpression "ytgo.packages.\${system}.default";
              description = "The ytgo package to use.";
            };

            settings = lib.mkOption {
              type = jsonFormat.type;
              default = { };
              example = {
                max_height = 720;
                cookies_from_browser = "firefox";
              };
              description = ''
                Settings written to {file}`ytgo/config.json`. See
                <https://github.com/jim-ww/ytgo#configuration> for the options.
              '';
            };
          };

          config = lib.mkIf cfg.enable {
            home.packages = [ cfg.package ];

            home.file."${configDir}/ytgo/config.json" = lib.mkIf (cfg.settings != { }) {
              source = jsonFormat.generate "ytgo-config.json" cfg.settings;
            };
          };
        };

      perSystem =
        { pkgs, ... }:
        let
          runtimeDeps = [
            pkgs.mpv
            pkgs.yt-dlp
          ];
          ytgoPkg = pkgs.buildGoModule rec {
            pname = "ytgo";
            version = "2.0.0";
            src = pkgs.lib.cleanSource ./.;
            vendorHash = "sha256-bhfYX4DIAr89CKUb9GsOukzt9sbFdbwHZ/AbEjapdz4=";

            ldflags = [
              "-s"
              "-w"
              "-X main.version=${version}"
            ];

            nativeBuildInputs = [ pkgs.makeWrapper ];

            postInstall = ''
              wrapProgram $out/bin/ytgo --prefix PATH : ${pkgs.lib.makeBinPath runtimeDeps}
            '';
          };
        in
        {
          packages.default = ytgoPkg;

          devShells.default = pkgs.mkShell {
            buildInputs = [ pkgs.go ] ++ runtimeDeps;
          };

          apps.default = flake-utils.lib.mkApp {
            drv = ytgoPkg;
          };
        };
    };
}
