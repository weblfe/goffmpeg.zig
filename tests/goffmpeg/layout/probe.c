/*
 * Layout probe for FFmpeg 9.0 public structs.
 *
 * The purego bindings access a few fields directly, so the Go offsets must
 * match the exact DLL build. This program prints sizeof/offsetof for the
 * subset used by tests/goffmpeg. Re-run it whenever FFmpeg is upgraded:
 *
 *   zig cc -target x86_64-windows-gnu -I ..\..\zig-out\include probe.c -o probe.exe
 *   .\probe.exe
 */
#include <stddef.h>
#include <stdio.h>

#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavutil/frame.h>
#include <libswscale/swscale.h>

#define S(t) printf("%s.size=%zu\n", #t, sizeof(t))
#define P(t, f) printf("%s.%s=%zu\n", #t, #f, offsetof(t, f))

int main(void) {
    S(AVFrame);
    P(AVFrame, data);
    P(AVFrame, linesize);
    P(AVFrame, extended_data);
    P(AVFrame, width);
    P(AVFrame, height);
    P(AVFrame, nb_samples);
    P(AVFrame, format);
    P(AVFrame, pict_type);
    P(AVFrame, pts);
    P(AVFrame, pkt_dts);
    P(AVFrame, time_base);
    P(AVFrame, quality);

    S(AVPacket);
    P(AVPacket, pts);
    P(AVPacket, dts);
    P(AVPacket, data);
    P(AVPacket, size);
    P(AVPacket, stream_index);
    P(AVPacket, flags);
    P(AVPacket, duration);
    P(AVPacket, time_base);

    S(AVCodecContext);
    P(AVCodecContext, priv_data);
    P(AVCodecContext, profile);
    P(AVCodecContext, level);
    P(AVCodecContext, codec_type);
    P(AVCodecContext, codec_id);
    P(AVCodecContext, bit_rate);
    P(AVCodecContext, global_quality);
    P(AVCodecContext, flags);
    P(AVCodecContext, time_base);
    P(AVCodecContext, width);
    P(AVCodecContext, height);
    P(AVCodecContext, gop_size);
    P(AVCodecContext, pix_fmt);
    P(AVCodecContext, max_b_frames);
    P(AVCodecContext, qmin);
    P(AVCodecContext, qmax);
    P(AVCodecContext, framerate);
    P(AVCodecContext, thread_count);

    S(AVFormatContext);
    P(AVFormatContext, duration);
    P(AVFormatContext, pb);
    P(AVFormatContext, nb_streams);
    P(AVFormatContext, streams);

    S(AVStream);
    P(AVStream, index);
    P(AVStream, id);
    P(AVStream, codecpar);
    P(AVStream, time_base);
    P(AVStream, avg_frame_rate);

    S(AVCodecParameters);
    P(AVCodecParameters, codec_type);
    P(AVCodecParameters, codec_id);
    P(AVCodecParameters, width);
    P(AVCodecParameters, height);
    P(AVCodecParameters, format);

    S(AVRational);

    printf("AVERROR(EAGAIN)=%d\n", AVERROR(EAGAIN));
    printf("AVERROR_EOF=%d\n", AVERROR_EOF);
    printf("AVERROR_INVALIDDATA=%d\n", AVERROR_INVALIDDATA);
    printf("AV_PIX_FMT_YUV420P=%d\n", AV_PIX_FMT_YUV420P);
    printf("AV_PIX_FMT_YUVJ420P=%d\n", AV_PIX_FMT_YUVJ420P);
    printf("AVMEDIA_TYPE_VIDEO=%d\n", AVMEDIA_TYPE_VIDEO);
    printf("AVIO_FLAG_WRITE=%d\n", AVIO_FLAG_WRITE);
    printf("SWS_BILINEAR=%d\n", SWS_BILINEAR);
    return 0;
}
