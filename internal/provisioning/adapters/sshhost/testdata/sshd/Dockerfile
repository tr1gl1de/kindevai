# Disposable Ubuntu server for the SSH provisioning integration tests (KIN-210). Users:
#   root     password and key login
#   nopass   key login, passwordless sudo
#   withpass password or key (with passphrase) login, sudo asks for the password
# Passwords and the authorized key come from the environment at start (entrypoint.sh). /run/systemd/system makes
# the preflight see systemd; a stub docker makes it see Docker, so the install never touches a real daemon.
FROM ubuntu:24.04
RUN apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends \
      openssh-server sudo curl ca-certificates git && rm -rf /var/lib/apt/lists/* && \
    mkdir -p /run/sshd /run/systemd/system && \
    useradd -m -s /bin/bash nopass && useradd -m -s /bin/bash withpass && \
    echo 'nopass ALL=(ALL) NOPASSWD:ALL' >/etc/sudoers.d/nopass && \
    echo 'withpass ALL=(ALL) ALL' >/etc/sudoers.d/withpass && chmod 0440 /etc/sudoers.d/*
COPY docker /usr/local/bin/docker
COPY entrypoint.sh /entrypoint.sh
RUN chmod 0755 /usr/local/bin/docker /entrypoint.sh
EXPOSE 22
CMD ["/entrypoint.sh"]
