/* Decode exactly one video packet with the DLL, bypassing find_stream_info. */
#include <stdio.h>
#include <string.h>
#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavutil/cpu.h>

int main(int argc, char **argv) {
    setbuf(stdout, NULL);
    if (argc < 2) return 2;
    const char *want = (argc > 2) ? argv[2] : "";
    int nosimd = (argc > 3 && strcmp(argv[3], "nosimd") == 0);
    if (nosimd) { av_force_cpu_flags(0); printf("simd=off\n"); }
    av_log_set_level(AV_LOG_INFO);

    AVFormatContext *fmt = NULL;
    int r = avformat_open_input(&fmt, argv[1], NULL, NULL);
    printf("open=%d\n", r);
    if (r < 0) return 1;

    const AVCodec *codec = NULL;
    int idx = av_find_best_stream(fmt, AVMEDIA_TYPE_VIDEO, -1, -1, &codec, 0);
    printf("find_best=%d default=%s\n", idx, codec ? codec->name : "(null)");
    if (idx < 0) return 1;
    if (want[0]) {
        codec = avcodec_find_decoder_by_name(want);
        printf("forced decoder=%s -> %s\n", want, codec ? codec->name : "(null)");
        if (!codec) return 1;
    }

    AVCodecContext *ctx = avcodec_alloc_context3(codec);
    r = avcodec_parameters_to_context(ctx, fmt->streams[idx]->codecpar);
    printf("par_to_ctx=%d %dx%d extradata=%d\n", r, ctx->width, ctx->height, ctx->extradata_size);
    ctx->thread_count = 1;
    r = avcodec_open2(ctx, codec, NULL);
    printf("codec_open=%d\n", r);
    if (r < 0) return 1;

    AVPacket *pkt = av_packet_alloc();
    AVFrame *fr = av_frame_alloc();
    for (int n = 0; n < 200; n++) {
        r = av_read_frame(fmt, pkt);
        if (r < 0) { printf("read=%d\n", r); break; }
        if (pkt->stream_index != idx) { av_packet_unref(pkt); continue; }
        printf("pkt size=%d pts=%lld dts=%lld\n", pkt->size, (long long)pkt->pts, (long long)pkt->dts);
        r = avcodec_send_packet(ctx, pkt);
        printf("send=%d\n", r);
        av_packet_unref(pkt);
        if (r < 0) break;
        r = avcodec_receive_frame(ctx, fr);
        printf("recv=%d %dx%d fmt=%d\n", r, fr->width, fr->height, fr->format);
        if (r >= 0) break;
    }
    av_frame_free(&fr);
    av_packet_free(&pkt);
    avcodec_free_context(&ctx);
    avformat_close_input(&fmt);
    printf("done\n");
    return 0;
}
