{
  lib,
  buildGoModule,
  version,
  commit,
  date,
}:

buildGoModule {
  pname = "pve-cli";
  inherit version;

  src = lib.cleanSource ../.;
  vendorHash = null;
  subPackages = [ "cmd/pc" ];

  ldflags = [
    "-s"
    "-w"
    "-X"
    "github.com/ciroiriarte/pve-cli/internal/version.Version=${version}"
    "-X"
    "github.com/ciroiriarte/pve-cli/internal/version.Commit=${commit}"
    "-X"
    "github.com/ciroiriarte/pve-cli/internal/version.Date=${date}"
  ];

  meta = {
    description = "Unofficial Proxmox VE command-line client";
    homepage = "https://github.com/ciroiriarte/pve-cli";
    license = lib.licenses.asl20;
    platforms = lib.platforms.unix;
    mainProgram = "pc";
  };
}
