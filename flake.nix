{
  description = "pve-cli: an unofficial Proxmox VE command-line client";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
      revision = self.shortRev or self.dirtyShortRev or "unknown";
      version = "unstable-${revision}";
      commit = revision;
      date = self.lastModifiedDate or "unknown";
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = import nixpkgs { inherit system; };
          pve-cli = pkgs.callPackage ./nix/package.nix { inherit version commit date; };
        in
        {
          inherit pve-cli;
          default = pve-cli;
        }
      );

      overlays.default = final: _prev: {
        pve-cli = final.callPackage ./nix/package.nix { inherit version commit date; };
      };

      devShells = forAllSystems (
        system:
        let
          pkgs = import nixpkgs { inherit system; };
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              go
              gopls
              gotools
              git
              gnumake
            ];
          };
        }
      );

      formatter = forAllSystems (system: (import nixpkgs { inherit system; }).nixfmt-rfc-style);
    };
}
