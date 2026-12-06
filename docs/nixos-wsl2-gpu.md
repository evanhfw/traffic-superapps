# GPU on NixOS under WSL2

The development workstation needs this in `/etc/nixos/configuration.nix`:

```nix
virtualisation.docker.enable = true;
virtualisation.docker.extraPackages = [
  (pkgs.runCommand "nvidia-cdi-hook-only" { } ''
    mkdir -p $out/bin
    ln -s ${pkgs.nvidia-container-toolkit.tools}/bin/nvidia-cdi-hook $out/bin/
  '')
];
users.users.nixos.extraGroups = [ "docker" ];
hardware.nvidia-container-toolkit = {
  enable = true;
  mount-nvidia-executables = false;
  mount-nvidia-docker-1-directories = false;
  mounts = [ { hostPath = "/usr/lib/wsl/lib/nvidia-smi"; containerPath = "/usr/bin/nvidia-smi"; } ];
  suppressNvidiaDriverAssertion = true;
};
systemd.services.nvidia-container-toolkit-cdi-generator.serviceConfig.ExecStartPost =
  pkgs.writeShellScript "cdi-add-gpu0" ''
    f=/run/cdi/nvidia-container-toolkit.json
    ${pkgs.jq}/bin/jq '.cdiVersion = "0.5.0" | .devices |= (. + [ (.[] | select(.name == "all") | .name = "0") ] | unique_by(.name))' $f > $f.tmp && mv $f.tmp $f
  '';
```

