{
  description = "ytgo nix flake";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-parts.url = "github:hercules-ci/flake-parts";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    inputs@{
      nixpkgs,
      flake-parts,
      flake-utils,
      ...
    }:
    flake-parts.lib.mkFlake { inherit inputs; } {
      systems = flake-utils.lib.defaultSystems;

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
