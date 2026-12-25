#!/usr/bin/env bash
# Host firewall setup for install-vps.sh. The caller provides log() and die().

firewalld_allow_port() {
  local zone=$1 port=$2 mode=$3 result
  local -a args=(--zone="$zone")
  if [[ $mode == permanent ]]; then args=(--permanent "${args[@]}"); fi
  if firewall-cmd "${args[@]}" --query-port="$port" >/dev/null; then
    return 0
  else
    result=$?
  fi
  (( result == 1 )) || die "Could not query $port in firewalld zone $zone ($mode)."
  firewall-cmd "${args[@]}" --add-port="$port" >/dev/null ||
    die "Could not allow $port in firewalld zone $zone ($mode)."
}

configure_host_firewall() {
  local dashboard_port=$1 port status zones_text zone ruleset filter_rules
  local managed=0
  local -a tcp_ports=(25 53 80 443 465 587 2525 "$dashboard_port")
  local -a zones=()

  if command -v ufw >/dev/null 2>&1; then
    status=$(ufw status) || die 'Could not inspect UFW status.'
    if [[ $status == *'Status: active'* ]]; then
      log 'Allowing Knock listener ports through UFW'
      for port in "${tcp_ports[@]}"; do
        ufw insert 1 allow "$port/tcp" comment knock >/dev/null ||
          die "Could not allow TCP $port through UFW."
      done
      ufw insert 1 allow 53/udp comment knock >/dev/null ||
        die 'Could not allow UDP 53 through UFW.'
      managed=1
    fi
  fi

  if command -v firewall-cmd >/dev/null 2>&1; then
    status=$(firewall-cmd --state 2>/dev/null) || status=
    if [[ $status == running ]]; then
      zones_text=$(firewall-cmd --get-active-zones) || die 'Could not inspect firewalld zones.'
      mapfile -t zones < <(printf '%s\n' "$zones_text" | awk '/^[^[:space:]]/ { print $1 }')
      if (( ${#zones[@]} == 0 )); then
        zone=$(firewall-cmd --get-default-zone) || die 'Could not inspect the default firewalld zone.'
        zones=("$zone")
      fi
      for zone in "${zones[@]}"; do
        log "Allowing Knock listener ports through firewalld zone $zone"
        for port in "${tcp_ports[@]}"; do
          firewalld_allow_port "$zone" "$port/tcp" runtime
          firewalld_allow_port "$zone" "$port/tcp" permanent
        done
        firewalld_allow_port "$zone" 53/udp runtime
        firewalld_allow_port "$zone" 53/udp permanent
      done
      managed=1
    fi
  fi

  if (( managed == 0 )); then
    if command -v nft >/dev/null 2>&1; then
      ruleset=$(nft list ruleset) || die 'Could not inspect nftables rules.'
      if [[ $ruleset == *'hook input'* || $ruleset == *'hook ingress'* ]]; then
        die "Unmanaged nftables input/ingress rules are active. Allow TCP ${tcp_ports[*]} and UDP 53 in those rules, then rerun; the installer will not overwrite custom firewall policy."
      fi
    fi
    for port in iptables-save ip6tables-save; do
      if command -v "$port" >/dev/null 2>&1; then
        filter_rules=$("$port" -t filter) || die "Could not inspect $port rules."
        if [[ $filter_rules == *':INPUT DROP'* || $filter_rules == *':INPUT REJECT'* || $filter_rules == *'-A INPUT '* ]]; then
          die "Unmanaged $port input rules are active. Allow TCP ${tcp_ports[*]} and UDP 53 in those rules, then rerun."
        fi
      fi
    done
    log 'No active host input firewall rules detected; provider and network firewalls must be configured separately.'
  fi
}
