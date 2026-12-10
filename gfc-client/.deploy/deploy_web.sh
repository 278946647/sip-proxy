#!/bin/sh
rm -rf /gfc-client/app/web/*
tar -xzf /tmp/web-dist.tgz -C /gfc-client/app/web/
echo "frontend deployed"
