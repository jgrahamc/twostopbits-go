# AppArmor profile for Two Stop Bits, made by "make apparmor". See README.md.
# The program can use its data, answer requests, look up names, and connect to
# the mail server and the Internet Archive. It can't run other programs or
# touch any other files, including its own program and source code.

abi <abi/3.0>,

include <tunables/global>

@{PROGRAM} = "PROGRAM_PATH"
@{DATA} = "DATA_PATH"

profile twostopbits @{PROGRAM} {
  @{PROGRAM} mr,

  # Data
  @{DATA}/ rw,
  @{DATA}/* rw,
  @{DATA}/{story,profile,vote,page,logs}/ rw,
  @{DATA}/{story,profile,vote,page}/* rw,
  # The logs can be written, but not read.
  @{DATA}/logs/* w,
  # Only you change these files.
  audit deny @{DATA}/{admins,private-credentials,app-email} wl,

  # Network
  network inet stream,
  network inet6 stream,
  network inet dgram,
  network inet6 dgram,
  /etc/{hosts,nsswitch.conf,resolv.conf,services} r,
  /{,var/}run/systemd/resolve/{,stub-}resolv.conf r,
  /{,var/}run/{NetworkManager,resolvconf}/resolv.conf r,
  /etc/ca-certificates/{,**} r,
  /etc/ssl/{,**} r,
  deny /etc/ssl/private/{,**} rwlkmx,
  /etc/pki/{,**} r,
  deny /etc/pki/**/private/{,**} rwlkmx,
  /usr/{,local/}share/ca-certificates/{,**} r,

  # Things that Go looks at
  @{PROC}/sys/net/core/somaxconn r,
  @{PROC}/@{pid}/{cgroup,mountinfo} r,
  @{sys}/fs/cgroup/{,**/}cpu.{max,cfs_period_us,cfs_quota_us} r,
  @{sys}/kernel/mm/transparent_hugepage/hpage_pmd_size r,
  /etc/{localtime,mime.types} r,
  /etc/apache2/mime.types r,
  /etc/apache/mime.types r,
  /usr/{,local/}share/mime/globals2 r,
  /usr/share/zoneinfo/** r,

  # Messages on the terminal
  /dev/null rw,
  /dev/{tty,console,pts/*} rw,

  # Ctrl-C and kill
  signal (receive) peer=unconfined,
  signal peer=twostopbits,

  include if exists <local/twostopbits>
}
