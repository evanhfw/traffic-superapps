FROM node:24.23.0-alpine3.24@sha256:da569d43a16b0fb87cfd57abdbf55e8bf7175a19683ebca4328bbddb68061a4c AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

# Deviates from tech-specs §3 (nginx:1.29-alpine) by human decision: smaller and non-root.
# Port 80 as uid 101 relies on Docker's default net.ipv4.ip_unprivileged_port_start=0.
FROM nginxinc/nginx-unprivileged:1.29.8-alpine3.23-slim@sha256:59678856b05324b7f6371f26eb1520be7fcd8bdc8ab380fc4913db8503e5a842
# "auto" counts host CPUs, which does not fit mem_limit 128m.
USER root
RUN sed -i -E 's/^worker_processes +auto;/worker_processes 2;/' /etc/nginx/nginx.conf \
    && grep -qx 'worker_processes 2;' /etc/nginx/nginx.conf
USER 101
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
