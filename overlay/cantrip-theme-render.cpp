#include <QBuffer>
#include <QColor>
#include <QDir>
#include <QFile>
#include <QGuiApplication>
#include <QImage>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLoggingCategory>
#include <QOffscreenSurface>
#include <QOpenGLContext>
#include <QOpenGLFramebufferObject>
#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickGraphicsDevice>
#include <QQuickItem>
#include <QQuickRenderControl>
#include <QQuickRenderTarget>
#include <QQuickWindow>
#include <QRegularExpression>
#include <QVector4D>

#include <algorithm>
#include <array>
#include <atomic>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <limits>
#include <memory>
#include <mutex>
#include <stdexcept>

#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>

namespace {
// See internal/themes/render-protocol.md. Only Go defines the drawing recipe.
constexpr int width = 480, height = 270, frameCount = 3;
constexpr int maxRequest = 8 << 10, maxPNG = 2 << 20, maxArtifact = 4 << 20;

std::atomic_bool pipelineRejected = false;
std::atomic_bool startingBackend = true;

void rendererLog(QtMsgType type, const QMessageLogContext &, const QString &message)
{
    // ShaderEffect.Compiled confirms QSB loading, not graphics pipeline creation.
    if (type == QtWarningMsg && message.startsWith("Failed to build graphics pipeline state"))
        pipelineRejected = true;
    {
        static std::mutex mutex;
        static qsizetype remaining = 7 << 10;
        const std::lock_guard lock(mutex);
        if (remaining > 1) {
            const auto text = message.left(remaining - 1).toUtf8();
            const auto size = std::min(text.size(), remaining - 1);
            std::fwrite(text.constData(), 1, size, stderr);
            std::fputc('\n', stderr);
            remaining -= size + 1;
        }
    }
    if (type == QtFatalMsg && startingBackend)
        std::_Exit(2);
}

int fail(const char *message, int code = 1)
{
    std::fprintf(stderr, "cantrip-theme-render: %s\n", message);
    return code;
}

float number(const QJsonValue &value)
{
    const double n = value.toDouble(std::numeric_limits<double>::quiet_NaN());
    if (!std::isfinite(n) || std::abs(n) > std::numeric_limits<float>::max())
        throw std::runtime_error("invalid request uniform");
    return static_cast<float>(n);
}

QVector4D vectorAt(const QJsonArray &values, qsizetype start)
{
    return {number(values[start]), number(values[start + 1]), number(values[start + 2]), number(values[start + 3])};
}

QVector4D vector(const QJsonValue &value)
{
    const auto values = value.toArray();
    if (values.size() != 4)
        throw std::runtime_error("invalid request vector");
    return vectorAt(values, 0);
}

struct Request {
    bool custom;
    QString cacheRoot, leaf;
    QVariantMap uniforms;
    std::array<QVariantMap, frameCount> frames;
};

Request readRequest()
{
    QByteArray input(maxRequest + 1, '\0');
    const auto count = std::fread(input.data(), 1, input.size(), stdin);
    if (count > maxRequest || std::ferror(stdin))
        throw std::runtime_error("request exceeds 8192 bytes or cannot be read");
    input.truncate(count);
    const auto root = QJsonDocument::fromJson(input).object();
    if (root.value("schema").toInt(-1) != 1)
        throw std::runtime_error("invalid request or unsupported request schema");
    const bool custom = root.contains("custom");
    if (root.value("width").toInt(-1) != width || root.value("height").toInt(-1) != height
        || custom == root.contains("builtin_index"))
        throw std::runtime_error("invalid request geometry or shader selection");
    const int style = custom ? 0 : root.value("builtin_index").toInt(-1);
    if (style < 0 || style > 16)
        throw std::runtime_error("invalid request built-in index");

    const auto artifact = root.value("custom").toObject();
    Request request{custom, artifact.value("cache_root").toString(), artifact.value("leaf").toString(), {}, {}};
    const auto uniforms = root.value("uniforms").toObject();
    request.uniforms = {{"opacity", number(uniforms.value("opacity"))}, {"u_style", style},
                        {"u_time", number(uniforms.value("time"))}, {"u_radius", number(uniforms.value("radius"))},
                        {"u_rect", vector(uniforms.value("rect"))}};
    for (const auto *key : {"accent", "secondary", "highlight", "warm"}) {
        const auto v = vector(uniforms.value(key));
        request.uniforms.insert(QString("u_") + key, QColor::fromRgbF(v.x(), v.y(), v.z(), v.w()));
    }

    const auto frames = root.value("frames").toArray();
    if (frames.size() != frameCount)
        throw std::runtime_error("invalid request frame count");
    for (int i = 0; i < frameCount; ++i) {
        const auto frame = frames[i].toObject();
        auto &properties = request.frames[i];
        properties = {{"u_level", number(frame.value("level"))}, {"u_bands", vector(frame.value("bands"))},
                      {"u_extra", vector(frame.value("extra"))}};
        const auto wave = frame.value("wave").toArray();
        if (wave.size() != 32)
            throw std::runtime_error("invalid request waveform");
        for (int j = 0; j < 8; ++j)
            properties.insert(QString("u_w%1").arg(j), vectorAt(wave, j * 4));
    }
    return request;
}

int openArtifact(const Request &request)
{
    static const QRegularExpression leafPattern("\\A[a-z0-9][a-z0-9-]{0,31}\\.[0-9a-f]{64}\\.qsb\\z");
    const auto &root = request.cacheRoot;
    if (!leafPattern.match(request.leaf).hasMatch() || root == "/" || !root.startsWith('/')
        || root != QDir::cleanPath(root) || root.contains(QChar(0)))
        return -1;

    constexpr int dirFlags = O_PATH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC;
    int dir = open("/", dirFlags);
    for (const auto &part : root.mid(1).split('/')) {
        if (dir < 0)
            return -1;
        const int child = openat(dir, QFile::encodeName(part).constData(), dirFlags);
        close(dir);
        dir = child;
    }
    if (dir < 0)
        return -1;

    struct stat info{};
    int fd = -1;
    if (fstat(dir, &info) == 0 && info.st_uid == geteuid() && (info.st_mode & 07777) == 0700)
        fd = openat(dir, QFile::encodeName(request.leaf).constData(), O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC);
    close(dir);
    if (fd >= 0 && (fstat(fd, &info) != 0 || !S_ISREG(info.st_mode) || info.st_uid != geteuid()
                    || (info.st_mode & 07777) != 0600 || info.st_size <= 0 || info.st_size > maxArtifact)) {
        close(fd);
        return -1;
    }
    return fd;
}

void selectOffscreenPlatform()
{
    // EGLFS over surfaceless Mesa provides a shader-capable context with no
    // display server or framebuffer device. The dummy screen is never shown.
    qputenv("QT_QPA_PLATFORM", "eglfs");
    qputenv("QT_QPA_EGLFS_INTEGRATION", "none");
    qputenv("QT_QPA_EGLFS_FB", "/dev/null");
    qputenv("QT_QPA_EGLFS_DISABLE_INPUT", "1");
    qputenv("QT_QPA_EGLFS_WIDTH", "96");
    qputenv("QT_QPA_EGLFS_HEIGHT", "64");
    qputenv("QT_QPA_EGLFS_PHYSICAL_WIDTH", "25");
    qputenv("QT_QPA_EGLFS_PHYSICAL_HEIGHT", "17");
    qputenv("EGL_PLATFORM", "surfaceless");
    qputenv("QML_DISABLE_DISK_CACHE", "1");
    // Qt's warning is part of failure detection; do not let logging rules disable it.
    QLoggingCategory::installFilter([](QLoggingCategory *category) {
        category->setEnabled(QtDebugMsg, false);
        category->setEnabled(QtInfoMsg, false);
        category->setEnabled(QtWarningMsg, true);
    });
    qInstallMessageHandler(rendererLog);
}

int drawStrip(const Request &request, const QDir &overlay, const QUrl &shader)
{
    QOpenGLContext context;
    if (!context.create())
        return fail("cannot create a surfaceless OpenGL context; check Qt EGLFS and Mesa", 2);
    QOffscreenSurface surface;
    surface.setFormat(context.format());
    surface.create();
    if (!surface.isValid() || !context.makeCurrent(&surface))
        return fail("cannot make the offscreen OpenGL context current", 2);

    const QSize size(width, height);
    QOpenGLFramebufferObject framebuffer(size, QOpenGLFramebufferObject::NoAttachment, GL_TEXTURE_2D, GL_RGBA8);
    if (!framebuffer.isValid())
        return fail("cannot allocate the offscreen RGBA framebuffer", 2);

    QQuickWindow::setGraphicsApi(QSGRendererInterface::OpenGL);
    QQuickRenderControl control;
    QQuickWindow window(&control);
    window.resize(size);
    window.contentItem()->setSize(size);
    window.setColor(Qt::transparent);
    window.setGraphicsDevice(QQuickGraphicsDevice::fromOpenGLContext(&context));
    window.setRenderTarget(QQuickRenderTarget::fromOpenGLTexture(framebuffer.texture(), size));
    if (!control.initialize() || window.rendererInterface()->graphicsApi() != QSGRendererInterface::OpenGL)
        return fail("cannot initialize Qt Quick OpenGL render control", 2);
    startingBackend = false;

    QQmlEngine engine;
    QQmlComponent component(&engine, QUrl::fromLocalFile(overlay.filePath("GlowEffect.qml")));
    auto uniforms = request.uniforms;
    const bool transparent = uniforms.value("opacity").toFloat() <= 0;
    // A culled zero-opacity item cannot trigger Qt's native validation.
    if (transparent)
        uniforms["opacity"] = 1.0;
    uniforms.insert("fragmentShader", shader);
    const std::unique_ptr<QObject> object(component.createWithInitialProperties(uniforms));
    auto *effect = qobject_cast<QQuickItem *>(object.get());
    if (!effect) {
        qWarning().noquote() << component.errorString();
        return fail("cannot load installed GlowEffect.qml", 2);
    }
    effect->setParentItem(window.contentItem());

    QImage strip(width * frameCount, height, QImage::Format_RGBA8888);
    if (strip.isNull())
        return fail("cannot allocate PNG strip");
    if (transparent)
        strip.fill(Qt::transparent);
    for (int i = 0; i < frameCount; ++i) {
        for (auto property = request.frames[i].constBegin(); property != request.frames[i].constEnd(); ++property) {
            if (!effect->setProperty(property.key().toLatin1().constData(), property.value()))
                return fail("installed GlowEffect.qml does not match the renderer uniforms", 2);
        }
        control.polishItems();
        control.beginFrame();
        control.sync();
        control.render();
        control.endFrame();
        if (window.handle())
            return fail("expected no native window");
        const auto shaderLoaded = effect->property("shaderLoaded");
        const auto shaderRejected = effect->property("shaderRejected");
        if (!shaderLoaded.isValid() || !shaderRejected.isValid())
            return fail("installed GlowEffect.qml does not provide shader status", 2);
        if (!shaderLoaded.toBool()) {
            if (!request.custom)
                return fail("cannot load packaged edge-glow.frag.qsb", 2);
            return fail("expected a loaded QSB", shaderRejected.toBool() ? 3 : 1);
        }
        if (pipelineRejected)
            return fail("Qt Quick rejected the shader graphics pipeline", 3);
        if (!context.makeCurrent(&surface))
            return fail("cannot switch back to the offscreen framebuffer context", 2);
        // toImage flips OpenGL's bottom-left origin. The framebuffer is
        // premultiplied; the PNG must store straight RGBA.
        const auto frame = framebuffer.toImage().convertToFormat(QImage::Format_RGBA8888);
        if (frame.size() != size)
            return fail("cannot read back the offscreen framebuffer");
        if (!transparent) {
            for (int y = 0; y < height; ++y)
                std::memcpy(strip.scanLine(y) + 4 * width * i, frame.constScanLine(y), 4 * width);
        }
    }
    QBuffer png;
    if (!png.open(QIODevice::WriteOnly) || !strip.save(&png, "PNG") || png.size() > maxPNG)
        return fail("cannot encode the offscreen PNG");
    if (std::fwrite(png.data().constData(), 1, png.size(), stdout) != size_t(png.size()) || std::fflush(stdout) != 0)
        return fail("cannot write the offscreen PNG");
    return 0;
}
} // namespace

int main(int argc, char **argv)
{
    if (argc != 2 || std::strcmp(argv[1], "--render-theme") != 0)
        return fail("expected --render-theme");
    try {
        const Request request = readRequest();
        if (qgetenv("QT_QUICK_BACKEND") == "software")
            return fail("Qt Quick's software scenegraph cannot draw shaders; use OpenGL", 2);
        QFile artifact;
        QString artifactPath;
        if (request.custom) {
            const int fd = openArtifact(request);
            if (fd < 0)
                return fail("invalid or unreadable QSB cache artifact");
            if (!artifact.open(fd, QIODevice::ReadOnly, QFileDevice::AutoCloseHandle)) {
                close(fd);
                return fail("cannot hold the validated QSB cache artifact open");
            }
            // ShaderEffect opens a URL. Retain the validated inode across its
            // load instead of resolving the sender's path a second time.
            artifactPath = QString("/proc/self/fd/%1").arg(fd);
        }
        selectOffscreenPlatform();
        QGuiApplication app(argc, argv);
        const QDir overlay(QDir(QCoreApplication::applicationDirPath()).absoluteFilePath("../../share/cantrip/overlay"));
        return drawStrip(request, overlay, QUrl::fromLocalFile(request.custom ? artifactPath : overlay.filePath("edge-glow.frag.qsb")));
    } catch (const std::exception &error) {
        return fail(error.what());
    }
}
