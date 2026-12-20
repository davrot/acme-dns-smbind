#!/bin/bash
# Pull the newest nginx image and restart the nginx service only if the image
# actually changed. Run from cron/systemd timer if you want unattended updates.

# Get current image ID (short format)
CURRENT_IMAGE=$(docker inspect --format='{{.Image}}' nginx 2>/dev/null | cut -d: -f2 | cut -c1-12)

# Pull the latest image
echo "Pulling latest image..."
docker pull nginx:alpine3.24-slim

# Get new image ID (short format)
NEW_IMAGE=$(docker images nginx:alpine3.24-slim --format '{{.ID}}')

echo "Current image: $CURRENT_IMAGE"
echo "Latest image:  $NEW_IMAGE"

# Compare and restart only if different
if [ -z "$CURRENT_IMAGE" ]; then
    echo "Container not found, starting it up..."
    cd /docker/compose/
    docker compose up -d nginx
elif [ "$CURRENT_IMAGE" != "$NEW_IMAGE" ]; then
    echo "New image detected, restarting container..."
    cd /docker/compose/
    docker compose down nginx
    docker compose up -d nginx
    echo "Update completed!"
else
    echo "Already running the latest version, no restart needed."
fi
