#!/bin/bash
# Create the shared docker network for the acme-dns deployment.
# Idempotent: succeeds quietly if the network already exists.
docker network create --subnet 172.30.0.0/24 \
  -o com.docker.network.bridge.name=br-acme acme-network 2>/dev/null \
  || echo "network acme-network already exists"
