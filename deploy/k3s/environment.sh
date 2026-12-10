case ${1:-} in
  beta)
    APP_NAMESPACE=conference-beta
    TEACHERS_NAMESPACE=teachers-beta
    TEACHERS_DOMAIN=beta.listolet.ru
    CALLS_DOMAIN=calls-beta.listolet.ru
    ROOM_NAMESPACE=beta
    MEDIA_NAMESPACE=teachers-media-beta
    MEDIA_TCP_PORT=7883
    MEDIA_UDP_PORT=7884
    ;;
  production)
    APP_NAMESPACE=conference
    TEACHERS_NAMESPACE=teachers
    TEACHERS_DOMAIN=listolet.ru
    CALLS_DOMAIN=calls.listolet.ru
    ROOM_NAMESPACE=
    MEDIA_NAMESPACE=teachers-media
    MEDIA_TCP_PORT=7881
    MEDIA_UDP_PORT=7882
    ;;
  *)
    printf 'Expected beta or production\n' >&2
    exit 2
    ;;
esac
export APP_NAMESPACE TEACHERS_NAMESPACE TEACHERS_DOMAIN CALLS_DOMAIN ROOM_NAMESPACE
export MEDIA_NAMESPACE MEDIA_TCP_PORT MEDIA_UDP_PORT
