#!/bin/sh
set -eu
printf 'root:%s\nwithpass:%s\n' "$ROOT_PASSWORD" "$USER_PASSWORD" | chpasswd
usermod -p "*" nopass # key login only, not a locked account
for h in /root /home/nopass /home/withpass; do
  mkdir -p "$h/.ssh"
  printf '%s\n' "$AUTHORIZED_KEY" >"$h/.ssh/authorized_keys"
  chmod 0700 "$h/.ssh"
  chmod 0600 "$h/.ssh/authorized_keys"
done
chown -R nopass:nopass /home/nopass/.ssh
chown -R withpass:withpass /home/withpass/.ssh
ssh-keygen -A >/dev/null
exec /usr/sbin/sshd -D -e -o PermitRootLogin=yes -o PasswordAuthentication=yes -o KbdInteractiveAuthentication=yes
