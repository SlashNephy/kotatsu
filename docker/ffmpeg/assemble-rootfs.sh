#!/usr/bin/env bash
# distroless の -ffmpeg イメージに載せる Debian のパッケージを、<出力先> に集める (設計書 2.4、#2508)。
#
#   assemble-rootfs.sh <出力先> <ベースの status.d> <パッケージ>... -- <実行ファイル>...
#
# 実行ファイルと、指定したパッケージ (VAAPI と QSV のドライバなど) が持つ ELF を起点に、ldd で依存をたどる。
# ドライバは libva と libvpl が実行中に読み込むので、ffmpeg の ldd には出ない。そこでドライバのパッケージも起点にする。
# 依存したファイルを持つパッケージは、そのファイルだけでなく、パッケージごとコピーする。
# ベースのイメージ (distroless) が持つパッケージはコピーしない。ただし、ELF を持つものは、ここのほうが新しければコピーする。
# Trivy などがパッケージの脆弱性を検査できるよう、コピーしたパッケージの記録を、distroless と同じ形で <出力先>/var/lib/dpkg/status.d/ に書く。
# 起点にした ELF の一覧を <出力先>.elfs に書く。組み立てた後の依存の確認に使う。
set -euo pipefail

out="$1"
base_status="$2"
shift 2
seeds=()
while [ "$1" != -- ]; do
  seeds+=("$1")
  shift
done
shift
elfs=("$@")

is_elf() {
  [ -f "$1" ] && [ "$(head -c 4 "$1" | od -An -tx1 | tr -d ' \n')" = 7f454c46 ]
}

# Mesa の VAAPI のドライバ (radeonsi_drv_video.so など) は、別のパッケージの libgallium へのリンクなので、リンクの先も起点にする。
declare -A seen
for pkg in "${seeds[@]}"; do
  while read -r file; do
    if is_elf "$file"; then
      real="$(readlink -f "$file")"
      if [ -z "${seen["$real"]:-}" ]; then
        seen["$real"]=1
        elfs+=("$real")
      fi
    fi
  done < <(dpkg-query -L "$pkg")
done

# 依存するファイルを、ldd でたどる。ldd は推移的な依存まで出す。
declare -A libs
for elf in "${elfs[@]}"; do
  # ldd が失敗したときに止まるよう、出力を変数に受けてから見る。パイプや if の中では set -e が効かない。
  deps="$(ldd "$elf")"
  if grep -F 'not found' <<< "$deps"; then
    echo "$elf has unresolved shared libraries" >&2
    exit 1
  fi
  while read -r lib; do
    libs["$lib"]=1
  done < <(awk '{ for (i = 1; i <= NF; i++) if ($i ~ /^\//) print $i }' <<< "$deps")
done

# ファイルを持つパッケージ。/lib は /usr/lib へのリンクなので、dpkg の記録にはどちらのパスもありうる。
declare -A packages
for pkg in "${seeds[@]}"; do
  packages["$pkg"]=1
done
for file in "${!libs[@]}" "${elfs[@]}"; do
  real="$(readlink -f "$file")"
  owner=""
  for path in "$real" "${real#/usr}" "$file"; do
    if owner="$(dpkg-query -S "$path" 2>/dev/null)"; then
      break
    fi
  done
  if [ -z "$owner" ]; then
    case "$file" in
      /usr/local/*) continue ;; # ソースからビルドしたもの。
    esac
    echo "no package owns $file" >&2
    exit 1
  fi
  packages["${owner%%:*}"]=1
done

# データだけのパッケージは ldd に出ないので、Depends をたどって足す。libdrm-amdgpu1 が使う amdgpu.ids は libdrm-common に、
# libstdc++6 などの copyright は gcc-14-base にある。ELF を持つパッケージ (libx11-xcb1 が依存する libx11-6 など) は、
# どの ELF も読み込まないので足さない。コマンドを持つパッケージ (debconf など) も、実行に使わないので足さない。
is_data_only() {
  local file
  while read -r file; do
    case "$file" in
      */bin/?* | */sbin/?*) return 1 ;;
    esac
    if is_elf "$file"; then
      return 1
    fi
  done < <(dpkg-query -L "$1")
  return 0
}
added=1
while [ "$added" = 1 ]; do
  added=0
  for pkg in "${!packages[@]}"; do
    for dep in $(dpkg-query -W -f '${Depends},${Pre-Depends}' "$pkg" | tr ',' '\n' | sed -E 's/\|.*//; s/\(.*\)//; s/:any//; s/[[:space:]]//g'); do
      if [ -n "${packages["$dep"]:-}" ] || [ -e "$base_status/$dep" ]; then
        continue
      fi
      # 仮想パッケージ (libva-driver-abi-1.22 など) は入っていない。
      if [ "$(dpkg-query -W -f '${db:Status-Status}' "$dep" 2>/dev/null)" != installed ]; then
        continue
      fi
      if ! is_data_only "$dep"; then
        continue
      fi
      packages["$dep"]=1
      added=1
    done
  done
done

# ベースのイメージ (distroless) も、Debian のセキュリティの更新をすぐには取り込まない。ベースのパッケージのうち、ELF を持つもの
# (libc6) は、ここ (apt-get upgrade で上げた Debian) のほうが新しければ、ベースのものに上書きしてコピーする。
# ELF を持たないパッケージは上書きしない。distroless は、これらを手を加えて入れている (base-files の os-release を書き換え、
# ca-certificates は証明書の束だけを置くなど)。
has_elf() {
  local file
  while read -r file; do
    if is_elf "$file"; then
      return 0
    fi
  done < <(dpkg-query -L "$1")
  return 1
}
declare -A newer
for record in "$base_status"/*; do
  pkg="${record##*/}"
  case "$pkg" in
    *.md5sums) continue ;;
  esac
  if [ "$(dpkg-query -W -f '${db:Status-Status}' "$pkg" 2>/dev/null)" != installed ]; then
    continue
  fi
  version="$(dpkg-query -W -f '${Version}' "$pkg")"
  base_version="$(sed -n 's/^Version: //p' "$record")"
  if dpkg --compare-versions "$version" gt "$base_version" && has_elf "$pkg"; then
    echo "$pkg is newer than the base image ($base_version -> $version)"
    newer["$pkg"]=1
    packages["$pkg"]=1
  fi
done

mkdir -p "$out/var/lib/dpkg/status.d"
copied=()
for pkg in $(printf '%s\n' "${!packages[@]}" | sort); do
  if [ -e "$base_status/$pkg" ] && [ -z "${newer["$pkg"]:-}" ]; then
    continue
  fi
  # OpenSSL を載せないために、ベースに base-nossl を選んでいる。
  case "$pkg" in
    openssl | openssl-* | libssl*)
      echo "$pkg must not be copied" >&2
      exit 1
      ;;
  esac
  while read -r file; do
    if [ -d "$file" ] && [ ! -L "$file" ]; then
      continue
    fi
    if [ ! -e "$file" ] && [ ! -L "$file" ]; then
      continue
    fi
    case "$file" in
      # 文書は、ライセンス (copyright) だけを残す (付録 B)。
      /usr/share/doc/*/copyright) ;;
      /usr/share/doc/* | /usr/share/doc-base/* | /usr/share/man/* | /usr/share/info/* | /usr/share/lintian/* | /usr/share/bug/*) continue ;;
    esac
    # ベースでは /lib などが /usr の下へのリンクなので、リンクの上にディレクトリを作らないよう、実際のパスにコピーする。
    dir="$out$(readlink -f "$(dirname "$file")")"
    mkdir -p "$dir"
    cp -a "$file" "$dir/"
  done < <(dpkg-query -L "$pkg")
  # libstdc++6 などは /usr/share/doc/<パッケージ> を別のパッケージ (gcc-14-base) の文書へのリンクにしている。
  # リンクの先を実体のファイルにして、どのパッケージの copyright もそのパッケージの名前で置く (付録 B)。
  copyright="$out/usr/share/doc/$pkg/copyright"
  if [ ! -f "$copyright" ] && [ -f "/usr/share/doc/$pkg/copyright" ]; then
    install -D -m 644 "/usr/share/doc/$pkg/copyright" "$copyright"
  fi
  if [ ! -f "$copyright" ]; then
    echo "$pkg has no copyright file" >&2
    exit 1
  fi
  # distroless と同じく、control の項目を Status を除いて書き、md5sums を並べる。
  dpkg-query -s "$pkg" | grep -v '^Status:' > "$out/var/lib/dpkg/status.d/$pkg"
  arch="$(dpkg-query -W -f '${Architecture}' "$pkg")"
  for md5sums in "/var/lib/dpkg/info/$pkg.md5sums" "/var/lib/dpkg/info/$pkg:$arch.md5sums"; do
    if [ -f "$md5sums" ]; then
      cp "$md5sums" "$out/var/lib/dpkg/status.d/$pkg.md5sums"
    fi
  done
  copied+=("$pkg")
done

printf '%s\n' "${elfs[@]}" > "$out.elfs"
echo "copied ${#copied[@]} packages: ${copied[*]}"
