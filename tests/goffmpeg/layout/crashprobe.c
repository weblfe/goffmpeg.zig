/* Capture the crashing RVA inside ffmpeg.dll so it can be symbolized. */
#include <windows.h>
#include <stdio.h>
#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>

static LONG WINAPI on_exception(EXCEPTION_POINTERS *ep) {
    HMODULE mod = GetModuleHandleA("ffmpeg.dll");
    uintptr_t base = (uintptr_t)mod;
    uintptr_t pc = (uintptr_t)ep->ExceptionRecord->ExceptionAddress;
    printf("CRASH base=%p pc=%p rva=0x%llx fault=0x%llx\n",
           (void *)base, (void *)pc,
           (unsigned long long)(pc - base),
           (unsigned long long)ep->ExceptionRecord->ExceptionInformation[1]);
    fflush(stdout);
    return EXCEPTION_CONTINUE_SEARCH;
}

int main(int argc, char **argv) {
    setbuf(stdout, NULL);
    AddVectoredExceptionHandler(1, on_exception);
    if (argc < 2) return 2;
    av_log_set_level(AV_LOG_INFO);

    AVFormatContext *fmt = NULL;
    int r = avformat_open_input(&fmt, argv[1], NULL, NULL);
    printf("open=%d\n", r);
    if (r < 0) return 1;

    const AVCodec *codec = NULL;
    int idx = av_find_best_stream(fmt, AVMEDIA_TYPE_VIDEO, -1, -1, &codec, 0);
    printf("find_best=%d codec=%s\n", idx, codec ? codec->name : "(null)");
    if (idx < 0) return 1;

    AVCodecContext *ctx = avcodec_alloc_context3(codec);
    r = avcodec_parameters_to_context(ctx, fmt->streams[idx]->codecpar);
    ctx->thread_count = 1;
    r = avcodec_open2(ctx, codec, NULL);
    printf("codec_open=%d\n", r);
    if (r < 0) return 1;

    AVPacket *pkt = av_packet_alloc();
    AVFrame *fr = av_frame_alloc();
    while ((r = av_read_frame(fmt, pkt)) >= 0) {
        if (pkt->stream_index != idx) { av_packet_unref(pkt); continue; }
        printf("sending pkt size=%d\n", pkt->size);
        r = avcodec_send_packet(ctx, pkt);
        printf("send=%d\n", r);
        av_packet_unref(pkt);
        break;
    }
    av_frame_free(&fr);
    av_packet_free(&pkt);
    avcodec_free_context(&ctx);
    avformat_close_input(&fmt);
    printf("done\n");
    return 0;
}
