ARG FRANKENPHP_IMAGE=dunglas/frankenphp:1-php8.4-bookworm
ARG XDEBUG_FROM=pecl

FROM ${FRANKENPHP_IMAGE} AS base

FROM base AS xdebug-pecl
RUN install-php-extensions xdebug

FROM base AS xdebug-src
COPY .xdebug-src /usr/src/xdebug
RUN cd /usr/src/xdebug \
    && phpize \
    && ./configure --enable-xdebug \
    && make -j"$(nproc)" \
    && make install \
    && docker-php-ext-enable xdebug \
    && rm -rf /usr/src/xdebug

FROM xdebug-${XDEBUG_FROM} AS final
RUN mkdir -p /tmp/xdebug-traces /tmp/xdebug-log && chmod 0777 /tmp/xdebug-traces /tmp/xdebug-log
WORKDIR /app
