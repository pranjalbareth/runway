#!/usr/bin/env bash
# Runs inside the kind node, once, when the disk below it reads far ahead.
#
# WSL2 reads 8 MB from disk around every page it needs. Linux normally reads
# 128 KB. The AWS providers are programs of 1 GB each, so with 8 MB they need
# all of it in memory, and a laptop spends its time reading them again and
# again. That setting belongs to the whole virtual machine, which is not ours
# to change. A loop device has a setting of its own, the normal one, so the
# images move onto one that lives inside this node. It uses direct I/O, or the
# 8 MB would come back through the disk underneath.
set -euo pipefail
disk=/var/images.ext4
store=/var/lib/containerd
# Looks for the unit and not for the mount: right after the node starts, the
# disk is there but not mounted yet, and it must not be formatted again.
if [ -e /etc/systemd/system/image-disk.service ]; then exit 0; fi

systemctl stop kubelet containerd
pkill -f containerd-shim || true
sleep 1
awk -v s="$store/" -v r="/run/containerd/" 'index($2,s)==1 || index($2,r)==1 {print $2}' /proc/mounts | sort -r | xargs -r umount -l
truncate -s 40G "$disk"
mkfs.ext4 -q -F -m 0 "$disk"
mkdir -p /mnt/images
mount -o loop,noatime "$disk" /mnt/images
cp -a "$store/." /mnt/images/
umount /mnt/images
rm -rf "${store:?}"/*
cat > /etc/systemd/system/image-disk.service <<UNIT
[Unit]
Description=Mount the image store with a normal read-ahead
Before=containerd.service
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh -c 'mount -o noatime \$\$(losetup --find --show --direct-io=on $disk) $store'
ExecStop=/bin/sh -c 'umount -l $store; losetup -j $disk | cut -d: -f1 | xargs -r losetup -d'
[Install]
WantedBy=multi-user.target
UNIT
mkdir -p /etc/systemd/system/containerd.service.d
printf '[Unit]\nRequires=image-disk.service\nAfter=image-disk.service\n' > /etc/systemd/system/containerd.service.d/images.conf
systemctl daemon-reload
systemctl enable -q image-disk.service
systemctl start image-disk.service
systemctl start containerd kubelet
