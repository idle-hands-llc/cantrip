#include <QGuiApplication>
#include <QImage>
#include <QOffscreenSurface>
#include <QOpenGLContext>
#include <QOpenGLFramebufferObject>
#include <QOpenGLFunctions>
#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickGraphicsDevice>
#include <QQuickItem>
#include <QQuickRenderControl>
#include <QQuickRenderTarget>
#include <QQuickWindow>

#include <atomic>
#include <cstdio>
#include <memory>

namespace {
std::atomic_bool pipelineRejected = false;

void watchPipeline(QtMsgType type, const QMessageLogContext &context, const QString &message)
{
    // ShaderEffect.Compiled only confirms QSB loading. Qt Quick emits this
    // warning when creating the actual graphics pipeline fails during render().
    if (type == QtWarningMsg && message.startsWith("Failed to build graphics pipeline state"))
        pipelineRejected = true;
    std::fprintf(stderr, "%s\n", qPrintable(qFormatLogMessage(type, context, message)));
}

int fail(const char *what)
{
    qCritical("%s", what);
    return 1;
}
} // namespace

int main(int argc, char **argv)
{
    if (qEnvironmentVariableIsSet("DISPLAY") || qEnvironmentVariableIsSet("WAYLAND_DISPLAY")
        || qEnvironmentVariableIsSet("WAYLAND_SOCKET"))
        return fail("offscreen proof requires no inherited display");
    QGuiApplication app(argc, argv);
    if (argc != 3)
        return fail("usage: qt-draw-proof Effect.qml fragment.qsb");

    QOpenGLContext context;
    if (!context.create())
        return fail("cannot create OpenGL context");
    QOffscreenSurface surface;
    surface.setFormat(context.format());
    surface.create();
    if (!surface.isValid() || !context.makeCurrent(&surface))
        return fail("cannot make offscreen OpenGL context current");
    qInfo("OpenGL renderer: %s", reinterpret_cast<const char *>(context.functions()->glGetString(GL_RENDERER)));

    const QSize size(96, 64);
    QOpenGLFramebufferObject framebuffer(size, QOpenGLFramebufferObject::NoAttachment, GL_TEXTURE_2D, GL_RGBA8);
    if (!framebuffer.isValid())
        return fail("cannot allocate RGBA framebuffer");

    QQuickWindow::setGraphicsApi(QSGRendererInterface::OpenGL);
    QQuickRenderControl control;
    QQuickWindow window(&control);
    window.resize(size);
    window.contentItem()->setSize(size);
    window.setColor(Qt::transparent);
    window.setGraphicsDevice(QQuickGraphicsDevice::fromOpenGLContext(&context));
    window.setRenderTarget(QQuickRenderTarget::fromOpenGLTexture(framebuffer.texture(), size));
    if (!control.initialize() || window.rendererInterface()->graphicsApi() != QSGRendererInterface::OpenGL)
        return fail("cannot initialize Qt Quick OpenGL render control");

    QQmlEngine engine;
    QQmlComponent component(&engine, QUrl::fromLocalFile(QString::fromLocal8Bit(argv[1])));
    const QUrl shader = QUrl::fromLocalFile(QString::fromLocal8Bit(argv[2]));
    const std::unique_ptr<QObject> object(component.createWithInitialProperties({{"shader", shader}}));
    auto *effect = qobject_cast<QQuickItem *>(object.get());
    if (!effect) {
        qCritical() << component.errors();
        return 1;
    }
    effect->setParentItem(window.contentItem());

    const auto previousHandler = qInstallMessageHandler(watchPipeline);
    control.polishItems();
    control.beginFrame();
    control.sync();
    control.render();
    control.endFrame();
    qInstallMessageHandler(previousHandler);

    if (window.handle() || !effect->property("shaderLoaded").toBool())
        return fail("expected a loaded QSB and no native window");
    if (pipelineRejected)
        return 3;
    if (!context.makeCurrent(&surface))
        return fail("cannot switch back to the proof framebuffer context");
    const QImage pixels = framebuffer.toImage().convertToFormat(QImage::Format_RGBA8888_Premultiplied);
    if (pixels.size() != size
        || std::fwrite(pixels.constBits(), 1, pixels.sizeInBytes(), stdout) != size_t(pixels.sizeInBytes()))
        return fail("cannot read back the proof framebuffer");
    return 0;
}
