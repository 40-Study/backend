# -*- coding: utf-8 -*-
"""Nội dung mẫu có nghĩa cho seed dữ liệu lớn (khoá học, bài học, quiz, bài tập code).

Mọi chuỗi ở đây là tiếng Việt thật, đủ để test UI/search/sort/filter: tên khoá, mô tả,
mục tiêu, yêu cầu, giáo trình theo chương, câu hỏi trắc nghiệm có giải thích.
"""

# ---------------------------------------------------------------------------
# Danh mục bổ sung: (slug, tên, slug cha hoặc None, mô tả, thứ tự)
# ---------------------------------------------------------------------------
CATEGORIES = [
    ("tri-tue-nhan-tao", "Trí tuệ nhân tạo", None, "Machine Learning, Deep Learning và ứng dụng LLM.", 7),
    ("bao-mat", "Bảo mật", None, "An toàn thông tin, bảo mật ứng dụng web và hệ thống.", 8),
    ("co-so-du-lieu", "Cơ sở dữ liệu", None, "SQL, NoSQL, thiết kế và tối ưu cơ sở dữ liệu.", 9),
    ("khoa-hoc-may-tinh", "Khoa học máy tính", None, "Cấu trúc dữ liệu, giải thuật và tư duy lập trình.", 10),
    ("tin-hoc-van-phong", "Tin học văn phòng", None, "Excel, Word, PowerPoint cho công việc hằng ngày.", 11),
    ("frontend", "Frontend", "lap-trinh-web", "HTML, CSS, JavaScript và các framework giao diện.", 1),
    ("backend", "Backend", "lap-trinh-web", "API, server, xác thực và kiến trúc phía máy chủ.", 2),
    ("lap-trinh-thi-dau", "Lập trình thi đấu", "khoa-hoc-may-tinh", "Luyện thuật toán cho kỳ thi HSG, ICPC.", 1),
]

TAGS = [
    "TypeScript", "Node.js", "Go", "Vue.js", "React Native", "Kotlin", "Swift", "PostgreSQL",
    "Machine Learning", "PyTorch", "LLM", "Pandas", "AWS", "GitHub Actions", "Linux", "Figma",
    "Unity", "C#", "Bảo mật", "C++", "Excel", "Thuật toán", "Next.js", "Rust", "Angular",
    "HTML", "Android", "iOS", "UI/UX", "Data Science", "SQL", "DevOps",
]

# ---------------------------------------------------------------------------
# Khoá học. Mỗi khoá:
#   slug, title, category, instructor(key), level, price, discount, status, tags,
#   short, objectives, requirements, audience, sections: [(tên chương, [bài...])],
#   code: có bài tập lập trình không, quiz: [(câu hỏi, [đáp án], chỉ số đúng, giải thích)]
# instructor key: "gv01".."gv12" (giáo viên seed mới) hoặc "teacher1"/"teacher2" (seed Go)
# ---------------------------------------------------------------------------
C = []


def course(**kw):
    kw.setdefault("discount", None)
    kw.setdefault("status", "published")
    kw.setdefault("code", False)
    kw.setdefault("featured", False)
    kw.setdefault("quiz", [])
    C.append(kw)


course(
    slug="javascript-hien-dai-es6", title="JavaScript hiện đại (ES6+) từ con số 0",
    category="frontend", instructor="gv01", level="beginner", price=399000, featured=True,
    tags=["JavaScript", "TypeScript"],
    short="Nắm chắc JavaScript hiện đại: biến, hàm, mảng, async/await và DOM qua 40+ ví dụ thực tế.",
    objectives=["Viết JavaScript ES6+ sạch và dễ đọc", "Hiểu closure, this, prototype", "Làm chủ Promise và async/await", "Thao tác DOM và xử lý sự kiện"],
    requirements=["Biết dùng máy tính cơ bản", "Đã cài trình duyệt Chrome hoặc Firefox"],
    audience=["Người mới bắt đầu học lập trình", "Sinh viên năm nhất CNTT"],
    code=True,
    sections=[
        ("Làm quen JavaScript", ["JavaScript chạy ở đâu?", "Biến: let, const và var", "Kiểu dữ liệu nguyên thuỷ", "Toán tử và biểu thức"]),
        ("Hàm và phạm vi", ["Khai báo hàm và arrow function", "Tham số mặc định và rest", "Scope và closure", "Từ khoá this"]),
        ("Mảng và đối tượng", ["map, filter, reduce", "Destructuring và spread", "Object và class", "Module ES6"]),
        ("Bất đồng bộ", ["Callback và event loop", "Promise", "async/await", "Gọi API với fetch"]),
        ("JavaScript trên trình duyệt", ["Chọn và sửa phần tử DOM", "Xử lý sự kiện", "LocalStorage", "Dự án: Todo App"]),
    ],
    quiz=[
        ("Từ khoá nào khai báo biến KHÔNG thể gán lại?", ["var", "let", "const", "static"], 2, "const tạo liên kết không thể gán lại; nội dung object vẫn có thể thay đổi."),
        ("Kết quả của typeof null là gì?", ["\"null\"", "\"object\"", "\"undefined\"", "\"number\""], 1, "Đây là lỗi lịch sử của JavaScript: typeof null trả về \"object\"."),
        ("Phương thức nào trả về mảng mới chỉ gồm phần tử thoả điều kiện?", ["map", "forEach", "filter", "reduce"], 2, "filter giữ lại phần tử mà callback trả về true."),
        ("await chỉ dùng được ở đâu (ngoài top-level module)?", ["Trong mọi hàm", "Trong hàm async", "Trong vòng lặp for", "Trong class"], 1, "await phải nằm trong hàm được khai báo async."),
        ("[...'abc'] cho kết quả gì?", ["['abc']", "['a','b','c']", "'abc'", "Lỗi cú pháp"], 1, "Spread trên chuỗi tách thành từng ký tự."),
    ],
)

course(
    slug="typescript-thuc-chien", title="TypeScript thực chiến cho dự án lớn",
    category="frontend", instructor="gv01", level="intermediate", price=599000, discount=449000,
    tags=["TypeScript", "JavaScript", "React"],
    short="Đưa TypeScript vào dự án thật: kiểu nâng cao, generic, cấu hình strict và refactor an toàn.",
    objectives=["Dùng kiểu union, intersection, generic thành thạo", "Cấu hình tsconfig strict", "Viết type cho thư viện bên thứ ba", "Refactor codebase JS sang TS"],
    requirements=["Đã biết JavaScript ES6+"],
    audience=["Lập trình viên frontend", "Lập trình viên Node.js"],
    code=True,
    sections=[
        ("Nền tảng kiểu", ["Kiểu cơ bản và suy luận kiểu", "Interface và type alias", "Union và narrowing", "Enum và literal type"]),
        ("Generic", ["Hàm generic", "Ràng buộc generic", "Utility types có sẵn", "Mapped và conditional types"]),
        ("TypeScript trong dự án", ["tsconfig và chế độ strict", "Khai báo kiểu cho thư viện", "TypeScript với React", "Chuyển dự án JS sang TS"]),
    ],
    quiz=[
        ("Utility type nào biến mọi thuộc tính thành tuỳ chọn?", ["Required<T>", "Partial<T>", "Readonly<T>", "Pick<T,K>"], 1, "Partial<T> thêm dấu ? cho mọi thuộc tính."),
        ("unknown khác any ở điểm nào?", ["Không khác", "unknown buộc phải thu hẹp kiểu trước khi dùng", "any an toàn hơn", "unknown chỉ dùng cho số"], 1, "Với unknown, trình biên dịch bắt bạn kiểm tra kiểu trước khi thao tác."),
        ("Cờ nào bật toàn bộ kiểm tra nghiêm ngặt?", ["noImplicitAny", "strict", "strictNullChecks", "esModuleInterop"], 1, "strict bật một nhóm các cờ kiểm tra, gồm noImplicitAny và strictNullChecks."),
        ("keyof { a: 1, b: 2 } có kiểu gì?", ["string", "'a' | 'b'", "number", "1 | 2"], 1, "keyof trả về union các khoá dạng literal."),
    ],
)

course(
    slug="nodejs-express-rest-api", title="Xây dựng REST API với Node.js & Express",
    category="backend", instructor="gv02", level="intermediate", price=699000, featured=True,
    tags=["Node.js", "JavaScript", "PostgreSQL"],
    short="Thiết kế và triển khai REST API hoàn chỉnh: xác thực JWT, phân trang, upload file, test và deploy.",
    objectives=["Thiết kế REST API chuẩn", "Xác thực JWT và phân quyền", "Kết nối PostgreSQL với Prisma", "Viết test và deploy lên cloud"],
    requirements=["Biết JavaScript cơ bản", "Đã từng dùng terminal"],
    audience=["Frontend muốn làm fullstack", "Sinh viên làm đồ án"],
    code=True,
    sections=[
        ("Khởi động", ["Node.js và npm", "Express: route đầu tiên", "Middleware", "Xử lý lỗi tập trung"]),
        ("Dữ liệu", ["Thiết kế schema", "Prisma ORM", "Phân trang và lọc", "Transaction"]),
        ("Bảo mật", ["Đăng ký, đăng nhập với bcrypt", "JWT access và refresh token", "Phân quyền theo vai trò", "Rate limit và CORS"]),
        ("Hoàn thiện", ["Upload file lên S3", "Viết test với Jest + Supertest", "Tài liệu OpenAPI", "Deploy với Docker"]),
    ],
    quiz=[
        ("Mã HTTP phù hợp khi tạo tài nguyên thành công?", ["200", "201", "204", "302"], 1, "201 Created kèm header Location trỏ tới tài nguyên mới."),
        ("Middleware Express nhận những tham số nào?", ["req, res", "req, res, next", "ctx, next", "event"], 1, "Middleware thường có chữ ký (req, res, next)."),
        ("Nên lưu mật khẩu người dùng thế nào?", ["Mã hoá base64", "Băm bằng bcrypt/argon2", "Lưu nguyên văn", "Mã hoá AES với khoá cố định"], 1, "Băm một chiều có salt như bcrypt/argon2 là chuẩn."),
        ("Phương thức nào là idempotent?", ["POST", "PUT", "PATCH luôn luôn", "Không có"], 1, "Gọi PUT nhiều lần với cùng dữ liệu cho cùng kết quả."),
    ],
)

course(
    slug="lap-trinh-backend-voi-go", title="Lập trình Backend với Go (Golang)",
    category="backend", instructor="gv02", level="intermediate", price=899000,
    tags=["Go", "PostgreSQL", "Docker"],
    short="Viết service Go hiệu năng cao: goroutine, channel, Gin, GORM, Redis và kiến trúc sạch.",
    objectives=["Nắm cú pháp và tư duy Go", "Lập trình đồng thời với goroutine/channel", "Xây API với Gin + GORM", "Tổ chức dự án theo clean architecture"],
    requirements=["Đã biết ít nhất một ngôn ngữ lập trình"],
    audience=["Backend developer", "Người muốn chuyển sang Go"],
    code=True,
    sections=[
        ("Cơ bản về Go", ["Cài đặt và go mod", "Kiểu, struct và method", "Interface", "Xử lý lỗi kiểu Go"]),
        ("Đồng thời", ["Goroutine", "Channel và select", "sync.WaitGroup, Mutex", "Context và huỷ tác vụ"]),
        ("Xây dựng API", ["Gin router và middleware", "GORM và migration", "Cache với Redis", "Viết test bảng (table-driven)"]),
    ],
    quiz=[
        ("Cách khởi chạy một goroutine?", ["thread f()", "go f()", "async f()", "spawn f()"], 1, "Từ khoá go chạy hàm trong goroutine mới."),
        ("Go xử lý lỗi chủ yếu bằng cách nào?", ["try/catch", "Trả về giá trị error", "Exception", "panic mọi nơi"], 1, "Hàm trả về error làm giá trị cuối, người gọi kiểm tra if err != nil."),
        ("Một type thoả interface khi nào?", ["Khai báo implements", "Có đủ các method của interface", "Kế thừa struct", "Đăng ký trong init"], 1, "Go dùng implicit interface: đủ method là thoả."),
        ("Đọc từ channel đã đóng và rỗng trả về gì?", ["Panic", "Giá trị zero và ok=false", "Block mãi mãi", "nil error"], 1, "Nhận từ channel đóng trả zero value ngay lập tức, ok=false."),
    ],
)

course(
    slug="html-css-responsive-cho-nguoi-moi", title="HTML & CSS Responsive cho người mới",
    category="frontend", instructor="gv03", level="beginner", price=0,
    tags=["HTML", "CSS"],
    short="Khoá miễn phí: dựng trang web đẹp, chạy tốt trên điện thoại với Flexbox và Grid.",
    objectives=["Viết HTML ngữ nghĩa", "Bố cục với Flexbox và Grid", "Responsive với media query", "Tự dựng landing page"],
    requirements=["Không cần kiến thức trước"],
    audience=["Học sinh, sinh viên", "Người chuyển ngành"],
    sections=[
        ("HTML", ["Cấu trúc trang HTML", "Thẻ văn bản và liên kết", "Form và input", "HTML ngữ nghĩa"]),
        ("CSS", ["Selector và độ ưu tiên", "Box model", "Flexbox", "CSS Grid"]),
        ("Responsive", ["Mobile-first", "Media query", "Đơn vị rem, vw, %", "Dự án: Landing page"]),
    ],
    quiz=[
        ("Thuộc tính nào bật Flexbox?", ["display: flex", "position: flex", "flex: on", "layout: flex"], 0, "display: flex biến phần tử thành flex container."),
        ("Thẻ nào mang ý nghĩa nội dung chính của trang?", ["<div>", "<main>", "<section>", "<span>"], 1, "<main> đánh dấu nội dung chính, duy nhất trên trang."),
        ("box-sizing: border-box làm gì?", ["Bỏ viền", "Tính padding và border vào width", "Thêm margin", "Ẩn overflow"], 1, "Kích thước khai báo đã bao gồm padding và border."),
        ("Mobile-first nghĩa là?", ["Chỉ hỗ trợ điện thoại", "Viết CSS cho màn nhỏ trước rồi mở rộng bằng min-width", "Dùng app native", "Ẩn nội dung trên desktop"], 1, "Bắt đầu từ màn nhỏ, thêm media query min-width cho màn lớn."),
    ],
)

course(
    slug="vuejs-3-pinia-thuc-chien", title="Vue.js 3 & Pinia thực chiến",
    category="frontend", instructor="gv03", level="intermediate", price=549000,
    tags=["Vue.js", "JavaScript", "TypeScript"],
    short="Composition API, Pinia, Vue Router và Vite qua dự án quản lý chi tiêu.",
    objectives=["Composition API", "Quản lý state với Pinia", "Định tuyến với Vue Router", "Tối ưu build với Vite"],
    requirements=["Biết JavaScript ES6"],
    audience=["Frontend developer"],
    sections=[
        ("Vue 3 cơ bản", ["Template và reactivity", "ref và reactive", "computed và watch", "Component và props"]),
        ("Ứng dụng nhiều trang", ["Vue Router", "Pinia store", "Gọi API và xử lý loading", "Form và validate"]),
        ("Dự án", ["Dựng giao diện quản lý chi tiêu", "Biểu đồ thống kê", "Kiểm thử với Vitest", "Deploy lên Vercel"]),
    ],
    quiz=[
        ("Hàm nào tạo giá trị reactive cho kiểu nguyên thuỷ?", ["reactive()", "ref()", "computed()", "watch()"], 1, "ref() bọc giá trị nguyên thuỷ trong object .value."),
        ("Pinia thay thế thư viện nào?", ["Vue Router", "Vuex", "Axios", "Vite"], 1, "Pinia là store chính thức thay Vuex."),
        ("computed khác method ở điểm nào?", ["Không khác", "computed được cache theo phụ thuộc", "method nhanh hơn", "computed không reactive"], 1, "computed chỉ tính lại khi phụ thuộc đổi."),
    ],
)

course(
    slug="react-native-da-nen-tang", title="React Native: Ứng dụng di động đa nền tảng",
    category="lap-trinh-mobile", instructor="gv04", level="intermediate", price=799000, featured=True,
    tags=["React Native", "React", "TypeScript"],
    short="Một codebase cho cả iOS và Android: Expo, navigation, gọi API, push notification.",
    objectives=["Dựng app với Expo", "Điều hướng nhiều màn hình", "Quản lý state và gọi API", "Phát hành lên store"],
    requirements=["Biết React cơ bản"],
    audience=["Web developer muốn làm mobile"],
    sections=[
        ("Bắt đầu", ["Expo và môi trường", "Component cốt lõi", "StyleSheet và Flexbox", "Danh sách với FlatList"]),
        ("Điều hướng & dữ liệu", ["React Navigation", "Gọi API với React Query", "Lưu trữ cục bộ", "Xác thực người dùng"]),
        ("Tính năng thiết bị", ["Camera và thư viện ảnh", "Push notification", "Bản đồ và vị trí", "Build và phát hành"]),
    ],
    quiz=[
        ("Component nào hiển thị danh sách dài hiệu quả?", ["ScrollView", "FlatList", "View", "Text"], 1, "FlatList chỉ render phần tử trong vùng nhìn thấy."),
        ("Expo giúp gì?", ["Thay thế React", "Đơn giản hoá build và truy cập API thiết bị", "Là database", "Chỉ chạy trên web"], 1, "Expo cung cấp SDK và công cụ build sẵn."),
        ("Đơn vị kích thước trong StyleSheet là?", ["px", "Không đơn vị (dp)", "rem", "em"], 1, "Giá trị số là density-independent pixels."),
    ],
)

course(
    slug="android-kotlin-jetpack-compose", title="Lập trình Android với Kotlin & Jetpack Compose",
    category="lap-trinh-mobile", instructor="gv04", level="intermediate", price=749000, status="pending_review",
    tags=["Kotlin", "Android"],
    short="Xây app Android hiện đại với Compose, ViewModel, Room và Hilt.",
    objectives=["Kotlin cho Android", "UI khai báo với Compose", "Kiến trúc MVVM", "Lưu dữ liệu với Room"],
    requirements=["Biết lập trình hướng đối tượng"],
    audience=["Lập trình viên Java muốn chuyển Kotlin"],
    sections=[
        ("Kotlin", ["Cú pháp Kotlin", "Null safety", "Coroutine", "Extension function"]),
        ("Jetpack Compose", ["Composable đầu tiên", "State và recomposition", "Layout và Modifier", "Navigation Compose"]),
        ("Kiến trúc", ["ViewModel và StateFlow", "Room database", "Dependency injection với Hilt", "Kiểm thử UI"]),
    ],
)

course(
    slug="swiftui-ios-co-ban", title="SwiftUI: Lập trình iOS từ cơ bản",
    category="lap-trinh-mobile", instructor="gv05", level="beginner", price=799000, discount=599000,
    tags=["Swift", "iOS"],
    short="Học Swift và SwiftUI để tự làm app iPhone đầu tiên và đưa lên App Store.",
    objectives=["Ngôn ngữ Swift", "Giao diện với SwiftUI", "Lưu dữ liệu với SwiftData", "Phát hành App Store"],
    requirements=["Máy Mac cài Xcode"],
    audience=["Người mới học iOS"],
    sections=[
        ("Swift", ["Biến, hằng và kiểu", "Optional", "Struct và class", "Closure"]),
        ("SwiftUI", ["View và modifier", "@State và @Binding", "List và NavigationStack", "Animation"]),
        ("Hoàn thiện app", ["SwiftData", "Gọi API với async/await", "Kiểm thử", "Đưa app lên App Store"]),
    ],
    quiz=[
        ("Optional trong Swift dùng để?", ["Biểu diễn giá trị có thể vắng", "Khai báo hằng", "Tạo vòng lặp", "Đa luồng"], 0, "Optional bọc giá trị có thể là nil."),
        ("@State dùng cho?", ["Dữ liệu toàn cục", "State cục bộ của view", "Network", "Database"], 1, "@State giữ state thuộc sở hữu của view."),
        ("Struct trong Swift là kiểu?", ["Tham chiếu", "Giá trị", "Con trỏ", "Protocol"], 1, "Struct là value type, được sao chép khi gán."),
    ],
)

course(
    slug="sql-postgresql-toi-uu-truy-van", title="SQL & PostgreSQL từ cơ bản đến tối ưu truy vấn",
    category="co-so-du-lieu", instructor="gv06", level="beginner", price=499000, featured=True,
    tags=["PostgreSQL", "SQL"],
    short="Viết SQL tự tin: JOIN, GROUP BY, window function, index và đọc EXPLAIN.",
    objectives=["Truy vấn SELECT, JOIN, GROUP BY", "Thiết kế bảng chuẩn hoá", "Window function và CTE", "Tối ưu bằng index và EXPLAIN"],
    requirements=["Không cần kiến thức trước"],
    audience=["Lập trình viên", "Data analyst"],
    code=True,
    sections=[
        ("Truy vấn cơ bản", ["SELECT và WHERE", "ORDER BY, LIMIT", "Hàm tổng hợp", "GROUP BY và HAVING"]),
        ("Kết nối dữ liệu", ["INNER và LEFT JOIN", "Subquery", "CTE với WITH", "Window function"]),
        ("Thiết kế & tối ưu", ["Chuẩn hoá dữ liệu", "Khoá chính, khoá ngoại", "Index B-tree", "Đọc EXPLAIN ANALYZE"]),
    ],
    quiz=[
        ("Mệnh đề nào lọc sau khi gom nhóm?", ["WHERE", "HAVING", "ORDER BY", "LIMIT"], 1, "HAVING lọc trên kết quả của GROUP BY."),
        ("LEFT JOIN trả về?", ["Chỉ dòng khớp", "Mọi dòng bảng trái, kèm dòng khớp bảng phải", "Mọi dòng bảng phải", "Tích Descartes"], 1, "Dòng bảng trái không khớp vẫn có, cột bên phải là NULL."),
        ("ROW_NUMBER() thuộc nhóm hàm nào?", ["Aggregate", "Window", "String", "Date"], 1, "Đây là window function, dùng với OVER()."),
        ("Index giúp gì?", ["Giảm dung lượng", "Tăng tốc tìm kiếm theo cột", "Tự sao lưu", "Mã hoá dữ liệu"], 1, "Index cho phép tra cứu nhanh mà không quét toàn bảng."),
    ],
)

course(
    slug="machine-learning-co-ban-scikit-learn", title="Machine Learning cơ bản với scikit-learn",
    category="tri-tue-nhan-tao", instructor="gv07", level="intermediate", price=1190000, featured=True,
    tags=["Machine Learning", "Python", "Pandas"],
    short="Hồi quy, phân loại, phân cụm và đánh giá mô hình với dữ liệu thật của Việt Nam.",
    objectives=["Hiểu quy trình ML", "Hồi quy và phân loại", "Đánh giá và chọn mô hình", "Triển khai mô hình đơn giản"],
    requirements=["Python cơ bản", "Toán phổ thông"],
    audience=["Sinh viên", "Data analyst"],
    sections=[
        ("Nền tảng", ["Machine Learning là gì?", "Chuẩn bị dữ liệu", "Chia tập train/test", "Feature engineering"]),
        ("Học có giám sát", ["Hồi quy tuyến tính", "Logistic regression", "Cây quyết định & Random Forest", "Đánh giá: precision, recall"]),
        ("Học không giám sát", ["K-Means", "PCA", "Phát hiện bất thường", "Dự án: dự đoán giá nhà Hà Nội"]),
    ],
    quiz=[
        ("Overfitting là gì?", ["Mô hình quá đơn giản", "Mô hình khớp quá tốt tập train nhưng kém trên dữ liệu mới", "Thiếu dữ liệu test", "Lỗi cài đặt"], 1, "Overfit học cả nhiễu của tập huấn luyện."),
        ("Bài toán dự đoán giá nhà thuộc loại?", ["Phân loại", "Hồi quy", "Phân cụm", "Giảm chiều"], 1, "Giá là giá trị liên tục nên là hồi quy."),
        ("K trong K-Means là?", ["Số đặc trưng", "Số cụm", "Số vòng lặp", "Số mẫu"], 1, "K là số cụm cần chia."),
        ("Recall đo điều gì?", ["Tỉ lệ dự đoán đúng trên tổng dự đoán dương", "Tỉ lệ bắt được trên tổng số dương thật", "Độ chính xác tổng", "Sai số trung bình"], 1, "Recall = TP / (TP + FN)."),
    ],
)

course(
    slug="deep-learning-voi-pytorch", title="Deep Learning với PyTorch",
    category="tri-tue-nhan-tao", instructor="gv07", level="advanced", price=1490000,
    tags=["PyTorch", "Machine Learning", "Python"],
    short="Mạng nơ-ron, CNN, RNN và Transformer — từ tensor đến huấn luyện trên GPU.",
    objectives=["Tensor và autograd", "Huấn luyện mạng nơ-ron", "CNN cho ảnh", "Transformer cơ bản"],
    requirements=["Đã học Machine Learning cơ bản", "Đại số tuyến tính"],
    audience=["Kỹ sư AI", "Sinh viên năm cuối"],
    sections=[
        ("PyTorch", ["Tensor", "Autograd", "Dataset và DataLoader", "Vòng lặp huấn luyện"]),
        ("Thị giác máy tính", ["Mạng tích chập", "Transfer learning", "Data augmentation", "Nhận diện biển số xe"]),
        ("Chuỗi & Transformer", ["RNN và LSTM", "Attention", "Transformer", "Fine-tune mô hình ngôn ngữ"]),
    ],
    quiz=[
        ("Hàm nào xoá gradient cũ trước bước lan truyền ngược?", ["loss.backward()", "optimizer.zero_grad()", "model.eval()", "torch.no_grad()"], 1, "Gradient cộng dồn nên cần zero_grad mỗi bước."),
        ("Lớp nào phù hợp nhất cho dữ liệu ảnh?", ["Linear", "Conv2d", "LSTM", "Embedding"], 1, "Conv2d khai thác cấu trúc không gian của ảnh."),
        ("model.eval() ảnh hưởng tới lớp nào?", ["Linear", "Dropout và BatchNorm", "Conv2d", "ReLU"], 1, "eval() tắt dropout và dùng thống kê đã học của BatchNorm."),
    ],
)

course(
    slug="ung-dung-llm-prompt-engineering", title="Ứng dụng LLM & Prompt Engineering",
    category="tri-tue-nhan-tao", instructor="gv08", level="all_levels", price=899000, discount=699000, featured=True,
    tags=["LLM", "Python"],
    short="Viết prompt hiệu quả, xây chatbot RAG và agent gọi công cụ cho doanh nghiệp.",
    objectives=["Kỹ thuật prompt", "RAG với vector database", "Tool calling và agent", "Đánh giá chất lượng đầu ra"],
    requirements=["Python cơ bản"],
    audience=["Lập trình viên", "Product manager"],
    code=True,
    sections=[
        ("Prompt", ["LLM hoạt động thế nào", "Prompt rõ ràng, có ví dụ", "Chain-of-thought", "Đầu ra có cấu trúc JSON"]),
        ("RAG", ["Embedding", "Vector database", "Chia nhỏ tài liệu", "Chatbot hỏi đáp nội quy công ty"]),
        ("Agent", ["Tool calling", "Vòng lặp agent", "Đánh giá và guardrail", "Đưa vào sản phẩm"]),
    ],
    quiz=[
        ("RAG là viết tắt của?", ["Random Access Generation", "Retrieval-Augmented Generation", "Rapid Agent Graph", "Recursive Answer Generator"], 1, "RAG truy xuất tài liệu liên quan rồi đưa vào ngữ cảnh."),
        ("Embedding dùng để?", ["Nén ảnh", "Biểu diễn ngữ nghĩa văn bản thành vector", "Mã hoá mật khẩu", "Dịch máy"], 1, "Văn bản gần nghĩa có vector gần nhau."),
        ("Cách giảm \"bịa\" thông tin hiệu quả?", ["Tăng temperature", "Cung cấp nguồn và yêu cầu trích dẫn", "Viết prompt ngắn hơn", "Bỏ system prompt"], 1, "Neo câu trả lời vào tài liệu và yêu cầu trích nguồn."),
    ],
)

course(
    slug="phan-tich-du-lieu-pandas-matplotlib", title="Phân tích dữ liệu với Pandas & Matplotlib",
    category="khoa-hoc-du-lieu", instructor="teacher2", level="beginner", price=549000,
    tags=["Pandas", "Python", "Data Science"],
    short="Làm sạch, tổng hợp và trực quan hoá dữ liệu bán hàng với Pandas.",
    objectives=["DataFrame và Series", "Làm sạch dữ liệu", "groupby và pivot", "Vẽ biểu đồ kể chuyện"],
    requirements=["Python cơ bản"],
    audience=["Nhân viên văn phòng", "Sinh viên kinh tế"],
    code=True,
    sections=[
        ("Pandas", ["Series và DataFrame", "Đọc CSV, Excel", "Lọc và sắp xếp", "Xử lý giá trị thiếu"]),
        ("Phân tích", ["groupby", "pivot_table", "Gộp bảng với merge", "Chuỗi thời gian"]),
        ("Trực quan hoá", ["Matplotlib cơ bản", "Seaborn", "Chọn biểu đồ phù hợp", "Báo cáo doanh thu quý"]),
    ],
    quiz=[
        ("Hàm nào đọc file CSV?", ["pd.load_csv", "pd.read_csv", "pd.open", "pd.csv"], 1, "pd.read_csv trả về DataFrame."),
        ("df.isna().sum() cho biết?", ["Tổng giá trị", "Số giá trị thiếu mỗi cột", "Số dòng", "Kiểu dữ liệu"], 1, "isna đánh dấu NaN, sum đếm theo cột."),
        ("Biểu đồ nào phù hợp thể hiện xu hướng theo thời gian?", ["Tròn", "Đường", "Phân tán", "Hộp"], 1, "Biểu đồ đường cho thấy xu hướng liên tục."),
    ],
)

course(
    slug="aws-cloud-practitioner", title="AWS Cloud Practitioner: nền tảng điện toán đám mây",
    category="devops-cloud", instructor="gv09", level="beginner", price=649000,
    tags=["AWS", "DevOps"],
    short="Hiểu các dịch vụ cốt lõi của AWS và sẵn sàng thi chứng chỉ Cloud Practitioner.",
    objectives=["Khái niệm điện toán đám mây", "EC2, S3, RDS, Lambda", "IAM và bảo mật", "Tính chi phí"],
    requirements=["Không cần kiến thức trước"],
    audience=["Người mới vào ngành", "Quản lý dự án"],
    sections=[
        ("Đám mây", ["Cloud là gì", "Region và Availability Zone", "Mô hình chia sẻ trách nhiệm", "Tài khoản AWS"]),
        ("Dịch vụ cốt lõi", ["EC2", "S3", "RDS", "Lambda"]),
        ("Vận hành", ["IAM", "CloudWatch", "Bảng giá và Budget", "Ôn thi chứng chỉ"]),
    ],
    quiz=[
        ("Dịch vụ lưu trữ đối tượng của AWS?", ["EC2", "S3", "RDS", "VPC"], 1, "S3 là Simple Storage Service."),
        ("IAM dùng để?", ["Quản lý định danh và quyền truy cập", "Giám sát", "Lưu log", "Tạo máy ảo"], 0, "IAM quản lý user, role và policy."),
        ("Lambda thuộc mô hình?", ["IaaS", "Serverless", "On-premise", "SaaS"], 1, "Lambda chạy code không cần quản lý máy chủ."),
    ],
)

course(
    slug="ci-cd-voi-github-actions", title="CI/CD với GitHub Actions",
    category="devops-cloud", instructor="gv09", level="intermediate", price=449000,
    tags=["GitHub Actions", "Docker", "Git"],
    short="Tự động test, build image và deploy mỗi lần push bằng GitHub Actions.",
    objectives=["Viết workflow YAML", "Ma trận test", "Build và push Docker image", "Deploy an toàn với môi trường"],
    requirements=["Biết Git cơ bản"],
    audience=["Developer", "DevOps"],
    sections=[
        ("Workflow", ["Khái niệm job, step, runner", "Trigger: push, pull_request", "Secrets và biến môi trường", "Cache dependency"]),
        ("Pipeline", ["Chạy test ma trận", "Build Docker image", "Deploy lên server qua SSH", "Môi trường và duyệt thủ công"]),
    ],
    quiz=[
        ("File workflow đặt ở đâu?", [".github/workflows/", "ci/", ".gitlab-ci.yml", "workflows/"], 0, "GitHub đọc file YAML trong .github/workflows."),
        ("Nên lưu mật khẩu deploy ở đâu?", ["Trong code", "GitHub Secrets", "README", "Commit message"], 1, "Secrets được mã hoá và che trong log."),
    ],
)

course(
    slug="linux-shell-cho-lap-trinh-vien", title="Linux & Shell cho lập trình viên",
    category="devops-cloud", instructor="gv10", level="beginner", price=0,
    tags=["Linux"],
    short="Khoá miễn phí: dùng terminal thành thạo, quản lý file, tiến trình và viết shell script.",
    objectives=["Lệnh cơ bản", "Phân quyền file", "Quản lý tiến trình", "Shell script tự động hoá"],
    requirements=["Có máy Linux, macOS hoặc WSL"],
    audience=["Mọi lập trình viên"],
    sections=[
        ("Terminal", ["Hệ thống file Linux", "ls, cd, cp, mv, rm", "Xem và tìm file", "Pipe và redirect"]),
        ("Hệ thống", ["Người dùng và phân quyền", "Tiến trình", "Quản lý gói", "SSH"]),
        ("Script", ["Biến và điều kiện", "Vòng lặp", "Hàm", "Cron"]),
    ],
    quiz=[
        ("chmod 755 cho quyền gì với owner?", ["Đọc", "Đọc + ghi", "Đọc + ghi + thực thi", "Không quyền"], 2, "7 = 4+2+1 = rwx."),
        ("Lệnh nào tìm chuỗi trong file?", ["find", "grep", "cat", "ls"], 1, "grep lọc dòng khớp mẫu."),
        ("Ký hiệu | dùng để?", ["Chạy nền", "Chuyển output lệnh trước làm input lệnh sau", "Ghi file", "Ghi chú"], 1, "Pipe nối stdout sang stdin."),
    ],
)

course(
    slug="thiet-ke-ui-voi-figma", title="Thiết kế UI với Figma từ A-Z",
    category="thiet-ke-ui-ux", instructor="gv11", level="beginner", price=499000, featured=True,
    tags=["Figma", "UI/UX"],
    short="Từ wireframe đến prototype: auto layout, component, design system và bàn giao cho dev.",
    objectives=["Thành thạo Figma", "Auto layout và component", "Xây design system", "Prototype và handoff"],
    requirements=["Tài khoản Figma miễn phí"],
    audience=["Người mới học thiết kế", "Developer muốn hiểu thiết kế"],
    sections=[
        ("Figma", ["Giao diện Figma", "Frame, shape, text", "Auto layout", "Constraints"]),
        ("Hệ thống thiết kế", ["Component và variant", "Màu và typography", "Lưới và khoảng cách", "Thư viện dùng chung"]),
        ("Hoàn thiện", ["Prototype tương tác", "Kiểm tra khả năng tiếp cận", "Handoff cho developer", "Dự án: app đặt đồ ăn"]),
    ],
    quiz=[
        ("Auto layout giống khái niệm nào trong CSS?", ["Float", "Flexbox", "Position absolute", "Table"], 1, "Auto layout xếp phần tử theo hàng/cột như Flexbox."),
        ("Variant dùng để?", ["Gom các trạng thái của một component", "Xuất ảnh", "Tạo màu", "Chia trang"], 0, "Variant gom các biến thể (hover, disabled...) vào một component."),
        ("Tỉ lệ tương phản tối thiểu WCAG AA cho chữ thường?", ["2:1", "3:1", "4.5:1", "7:1"], 2, "WCAG AA yêu cầu 4.5:1 cho văn bản thường."),
    ],
)

course(
    slug="ux-research-thiet-ke-trai-nghiem", title="UX Research & Thiết kế trải nghiệm",
    category="thiet-ke-ui-ux", instructor="gv11", level="intermediate", price=599000, status="pending_review",
    tags=["UI/UX", "Figma"],
    short="Phỏng vấn người dùng, persona, user journey và kiểm thử khả dụng.",
    objectives=["Lập kế hoạch nghiên cứu", "Phỏng vấn và khảo sát", "Persona và journey map", "Usability test"],
    requirements=["Đã biết thiết kế UI cơ bản"],
    audience=["UI designer", "Product owner"],
    sections=[
        ("Nghiên cứu", ["Câu hỏi nghiên cứu", "Phỏng vấn người dùng", "Khảo sát", "Tổng hợp insight"]),
        ("Thiết kế", ["Persona", "User journey", "Information architecture", "Usability testing"]),
    ],
)

course(
    slug="lam-game-2d-voi-unity", title="Làm game 2D với Unity & C#",
    category="lap-trinh-game", instructor="gv12", level="beginner", price=699000,
    tags=["Unity", "C#"],
    short="Tự làm game platformer 2D hoàn chỉnh: nhân vật, va chạm, âm thanh, UI và xuất bản.",
    objectives=["C# cho Unity", "Vật lý 2D và va chạm", "Animation", "Xuất bản game lên itch.io"],
    requirements=["Máy tính cài được Unity Hub"],
    audience=["Học sinh, sinh viên yêu thích game"],
    code=True,
    sections=[
        ("Unity", ["Giao diện Unity", "GameObject và Component", "C# script đầu tiên", "Prefab"]),
        ("Gameplay", ["Di chuyển nhân vật", "Rigidbody2D và va chạm", "Animation", "Kẻ địch và AI đơn giản"]),
        ("Hoàn thiện", ["UI điểm số", "Âm thanh", "Màn chơi và lưu tiến trình", "Build và xuất bản"]),
    ],
    quiz=[
        ("Hàm nào chạy mỗi khung hình?", ["Start()", "Update()", "Awake()", "OnDestroy()"], 1, "Update được gọi một lần mỗi frame."),
        ("Prefab là gì?", ["Script", "Mẫu GameObject tái sử dụng", "Scene", "Âm thanh"], 1, "Prefab là bản mẫu có thể tạo nhiều instance."),
        ("Va chạm vật lý 2D cần component nào?", ["Rigidbody2D + Collider2D", "Transform", "Animator", "AudioSource"], 0, "Cần Rigidbody2D và Collider2D để engine vật lý xử lý."),
    ],
)

course(
    slug="bao-mat-ung-dung-web-owasp", title="Bảo mật ứng dụng Web (OWASP Top 10)",
    category="bao-mat", instructor="gv10", level="intermediate", price=849000,
    tags=["Bảo mật", "Node.js"],
    short="Hiểu và phòng chống SQL injection, XSS, CSRF, IDOR qua phòng lab thực hành.",
    objectives=["OWASP Top 10", "Phòng chống injection", "Xác thực và quản lý phiên an toàn", "Kiểm thử bảo mật cơ bản"],
    requirements=["Biết lập trình web"],
    audience=["Web developer", "QA"],
    sections=[
        ("Lỗ hổng phổ biến", ["SQL Injection", "Cross-Site Scripting", "CSRF", "IDOR và kiểm soát truy cập"]),
        ("Phòng thủ", ["Xác thực an toàn", "Quản lý bí mật", "Security headers", "Ghi log và giám sát"]),
    ],
    quiz=[
        ("Cách phòng SQL injection tốt nhất?", ["Escape thủ công", "Câu lệnh tham số hoá", "Giấu lỗi", "Dùng NoSQL"], 1, "Prepared statement tách dữ liệu khỏi câu lệnh."),
        ("IDOR là lỗi gì?", ["Thiếu kiểm tra quyền khi truy cập đối tượng theo ID", "Lỗi giao diện", "Sai mã hoá", "Tràn bộ đệm"], 0, "Người dùng đổi ID để xem dữ liệu của người khác."),
        ("Header nào giảm rủi ro XSS?", ["Content-Security-Policy", "Content-Type", "Accept", "Host"], 0, "CSP giới hạn nguồn script được chạy."),
    ],
)

course(
    slug="cau-truc-du-lieu-giai-thuat-cpp", title="Cấu trúc dữ liệu & Giải thuật (C++)",
    category="khoa-hoc-may-tinh", instructor="gv06", level="intermediate", price=699000, featured=True,
    tags=["C++", "Thuật toán"],
    short="Mảng, danh sách, cây, đồ thị, quy hoạch động — luyện 100+ bài phỏng vấn và thi đấu.",
    objectives=["Phân tích độ phức tạp", "Cấu trúc dữ liệu cốt lõi", "Đồ thị và cây", "Quy hoạch động"],
    requirements=["Biết một ngôn ngữ lập trình"],
    audience=["Sinh viên ôn phỏng vấn", "Học sinh thi HSG"],
    code=True,
    sections=[
        ("Nền tảng", ["Độ phức tạp Big-O", "Mảng và chuỗi", "Hai con trỏ", "Tìm kiếm nhị phân"]),
        ("Cấu trúc dữ liệu", ["Stack và Queue", "Hash map", "Heap", "Cây nhị phân tìm kiếm"]),
        ("Đồ thị", ["BFS và DFS", "Dijkstra", "Cây khung nhỏ nhất", "Sắp xếp tô-pô"]),
        ("Quy hoạch động", ["Ý tưởng quy hoạch động", "Bài toán cái túi", "Dãy con tăng dài nhất", "Quy hoạch động trên cây"]),
    ],
    quiz=[
        ("Độ phức tạp tìm kiếm nhị phân?", ["O(n)", "O(log n)", "O(n log n)", "O(1)"], 1, "Mỗi bước loại một nửa phạm vi."),
        ("Cấu trúc nào hoạt động LIFO?", ["Queue", "Stack", "Heap", "Hash map"], 1, "Stack: vào sau ra trước."),
        ("BFS dùng cấu trúc dữ liệu nào?", ["Stack", "Queue", "Heap", "Cây"], 1, "BFS duyệt theo lớp bằng hàng đợi."),
        ("Dijkstra không dùng được khi?", ["Đồ thị có hướng", "Có cạnh trọng số âm", "Đồ thị thưa", "Có chu trình"], 1, "Cạnh âm phá vỡ tính đúng của Dijkstra."),
    ],
)

course(
    slug="python-co-ban-cho-hoc-sinh", title="Python cơ bản cho học sinh THCS",
    category="khoa-hoc-may-tinh", instructor="gv05", level="beginner", price=0,
    tags=["Python", "Thuật toán"],
    short="Khoá miễn phí giúp học sinh lớp 6-9 làm quen tư duy lập trình bằng Python qua trò chơi nhỏ.",
    objectives=["Tư duy thuật toán", "Biến, điều kiện, vòng lặp", "Hàm và danh sách", "Làm trò chơi đoán số"],
    requirements=["Học sinh từ lớp 6"],
    audience=["Học sinh THCS", "Giáo viên Tin học"],
    code=True,
    sections=[
        ("Bắt đầu", ["Python là gì?", "In ra màn hình", "Biến và phép tính", "Nhập dữ liệu"]),
        ("Điều khiển", ["Câu lệnh if", "Vòng lặp for", "Vòng lặp while", "Trò chơi đoán số"]),
        ("Hàm và danh sách", ["Hàm", "Danh sách", "Duyệt danh sách", "Bài tập tổng hợp"]),
    ],
    quiz=[
        ("Lệnh nào in ra màn hình?", ["print()", "input()", "echo", "write"], 0, "print() hiển thị nội dung ra màn hình."),
        ("range(3) sinh dãy nào?", ["1,2,3", "0,1,2", "0,1,2,3", "3"], 1, "range(n) bắt đầu từ 0 và dừng trước n."),
        ("Kết quả 7 // 2 là?", ["3.5", "3", "4", "1"], 1, "// là chia lấy phần nguyên."),
    ],
)

course(
    slug="excel-nang-cao-cho-cong-viec", title="Tin học văn phòng: Excel nâng cao",
    category="tin-hoc-van-phong", instructor="gv08", level="intermediate", price=299000,
    tags=["Excel"],
    short="VLOOKUP/XLOOKUP, PivotTable, Power Query và dashboard báo cáo cho dân văn phòng.",
    objectives=["Hàm tra cứu", "PivotTable", "Power Query", "Dashboard"],
    requirements=["Đã dùng Excel cơ bản"],
    audience=["Nhân viên văn phòng", "Kế toán"],
    sections=[
        ("Hàm", ["IF lồng nhau và IFS", "XLOOKUP", "SUMIFS, COUNTIFS", "Hàm ngày tháng"]),
        ("Phân tích", ["PivotTable", "Biểu đồ động", "Power Query", "Dashboard doanh thu"]),
    ],
    quiz=[
        ("Hàm nào tra cứu được cả hai chiều trái/phải?", ["VLOOKUP", "XLOOKUP", "HLOOKUP", "INDEX"], 1, "XLOOKUP không bị giới hạn cột tra cứu nằm bên trái."),
        ("PivotTable dùng để?", ["Vẽ hình", "Tổng hợp dữ liệu nhanh theo nhiều chiều", "Bảo mật file", "Gửi email"], 1, "PivotTable gom nhóm và tổng hợp dữ liệu."),
    ],
)

# Khoá ở trạng thái khác published để test luồng duyệt/quản trị
course(
    slug="nextjs-14-app-router", title="Next.js 14 App Router (bản nháp)",
    category="frontend", instructor="teacher1", level="intermediate", price=799000, status="draft",
    tags=["Next.js", "React"],
    short="Server Components, Server Actions và tối ưu hiệu năng với Next.js 14.",
    objectives=["App Router", "Server Components", "Caching"], requirements=["Biết React"], audience=["Frontend developer"],
    sections=[("App Router", ["Cấu trúc thư mục app/", "Layout và template", "Loading và error"]), ("Dữ liệu", ["Server Components", "Server Actions"])],
)
course(
    slug="rust-co-ban", title="Rust cơ bản: an toàn bộ nhớ không cần GC",
    category="khoa-hoc-may-tinh", instructor="gv02", level="advanced", price=999000, status="draft",
    tags=["Rust"],
    short="Ownership, borrowing, lifetime và lập trình hệ thống với Rust.",
    objectives=["Ownership", "Trait", "Async Rust"], requirements=["Biết C/C++ hoặc Go"], audience=["Lập trình viên hệ thống"],
    sections=[("Ownership", ["Ownership và move", "Borrowing", "Lifetime"])],
)
course(
    slug="kiem-tien-online-voi-lap-trinh", title="Kiếm tiền online nhanh với lập trình",
    category="lap-trinh-web", instructor="gv12", level="all_levels", price=1990000, status="rejected",
    tags=["JavaScript"],
    short="Bí quyết kiếm 100 triệu/tháng chỉ sau 7 ngày học.",
    objectives=["Làm giàu nhanh"], requirements=["Không"], audience=["Mọi người"],
    sections=[("Giới thiệu", ["Tại sao bạn nên học khoá này", "Câu chuyện thành công"])],
    rejection="Tiêu đề và mô tả hứa hẹn thu nhập phi thực tế, nội dung chưa đủ tối thiểu 3 chương. Vui lòng chỉnh sửa trước khi gửi lại.",
)
course(
    slug="angularjs-1x-co-ban", title="AngularJS 1.x cơ bản (ngừng cập nhật)",
    category="frontend", instructor="gv03", level="beginner", price=199000, status="archived",
    tags=["Angular", "JavaScript"],
    short="Khoá cũ về AngularJS 1.x, đã lưu trữ vì framework ngừng hỗ trợ.",
    objectives=["Directive", "Controller"], requirements=["Biết JavaScript"], audience=["Bảo trì hệ thống cũ"],
    sections=[("AngularJS", ["Module và controller", "Directive", "Service"])],
)

COURSES = C

# ---------------------------------------------------------------------------
# Bài tập lập trình (course_exercises + assignments). (title, mô tả, độ khó, starter python, tests[(input, output)])
# ---------------------------------------------------------------------------
EXERCISES = [
    ("Tổng hai số", "Đọc hai số nguyên a, b trên một dòng và in ra a + b.", "easy",
     "a, b = map(int, input().split())\n# TODO: in ra tổng\n",
     [("1 2", "3"), ("-5 10", "5"), ("1000000 2000000", "3000000"), ("0 0", "0")]),
    ("Đảo ngược chuỗi", "Đọc một chuỗi và in ra chuỗi đảo ngược.", "easy",
     "s = input()\n# TODO\n",
     [("hello", "olleh"), ("40study", "yduts04"), ("a", "a"), ("racecar", "racecar")]),
    ("FizzBuzz", "Cho n, in các số từ 1 đến n; bội của 3 in Fizz, bội của 5 in Buzz, bội của 15 in FizzBuzz, mỗi giá trị một dòng.", "easy",
     "n = int(input())\n",
     [("5", "1\n2\nFizz\n4\nBuzz"), ("15", "1\n2\nFizz\n4\nBuzz\nFizz\n7\n8\nFizz\nBuzz\n11\nFizz\n13\n14\nFizzBuzz"), ("1", "1")]),
    ("Kiểm tra số nguyên tố", "Cho n (1 ≤ n ≤ 10^9), in YES nếu n là số nguyên tố, ngược lại in NO.", "medium",
     "n = int(input())\n",
     [("2", "YES"), ("1", "NO"), ("97", "YES"), ("1000000007", "YES"), ("1000000000", "NO")]),
    ("Đếm nguyên âm", "Đếm số nguyên âm (a, e, i, o, u, không phân biệt hoa thường) trong chuỗi.", "easy",
     "s = input()\n",
     [("Hello World", "3"), ("xyz", "0"), ("AEIOU", "5")]),
    ("Tổng dãy con lớn nhất", "Cho n và dãy n số nguyên, in tổng lớn nhất của một dãy con liên tiếp khác rỗng (Kadane).", "medium",
     "n = int(input())\na = list(map(int, input().split()))\n",
     [("5\n-2 1 -3 4 -1", "4"), ("3\n-1 -2 -3", "-1"), ("6\n2 -1 2 3 -9 4", "6")]),
    ("Tìm kiếm nhị phân", "Cho dãy tăng n phần tử và q truy vấn x, mỗi truy vấn in vị trí (0-based) của x hoặc -1.", "medium",
     "n, q = map(int, input().split())\na = list(map(int, input().split()))\n",
     [("5 3\n1 3 5 7 9\n7\n2\n1", "3\n-1\n0"), ("1 1\n42\n42", "0")]),
    ("Chuỗi ngoặc hợp lệ", "Cho chuỗi gồm ()[]{}; in YES nếu các ngoặc đóng mở hợp lệ.", "medium",
     "s = input()\n",
     [("()[]{}", "YES"), ("([)]", "NO"), ("{[()]}", "YES"), ("(", "NO")]),
    ("Đường đi ngắn nhất trên lưới", "Cho lưới n×m gồm . và #, tìm số bước ít nhất từ góc trên trái tới góc dưới phải (BFS), in -1 nếu không tới được.", "hard",
     "n, m = map(int, input().split())\ng = [input() for _ in range(n)]\n",
     [("3 3\n...\n.#.\n...", "4"), ("2 2\n.#\n#.", "-1")]),
    ("Dãy con tăng dài nhất", "Cho dãy n số, in độ dài dãy con tăng nghiêm ngặt dài nhất (n ≤ 10^5).", "hard",
     "n = int(input())\na = list(map(int, input().split()))\n",
     [("6\n10 9 2 5 3 7", "3"), ("4\n1 2 3 4", "4"), ("3\n3 2 1", "1")]),
]

# Ngân hàng câu chữ cho thảo luận/đánh giá/tin nhắn
REVIEW_GOOD = [
    "Giảng viên giải thích rất dễ hiểu, ví dụ sát thực tế. Học xong mình tự làm được dự án nhỏ.",
    "Nội dung có hệ thống, bài tập vừa sức. Đáng tiền!",
    "Khoá học chất lượng, phần dự án cuối khoá rất hay. Mong có thêm phần nâng cao.",
    "Video rõ ràng, tốc độ vừa phải. Thầy trả lời câu hỏi trong phần thảo luận khá nhanh.",
    "Mình đã thử nhiều khoá trên mạng nhưng khoá này giải thích bản chất tốt nhất.",
    "Học xong đã áp dụng được ngay vào công việc ở công ty. Cảm ơn giảng viên!",
    "Rất phù hợp cho người mới, lộ trình rõ ràng từng bước.",
    "Bài giảng ngắn gọn, đi thẳng vào vấn đề, có tài liệu tải về đầy đủ.",
]
REVIEW_MID = [
    "Nội dung ổn nhưng một số video âm thanh hơi nhỏ.",
    "Phần đầu hay, phần cuối hơi vội. Mong giảng viên cập nhật thêm.",
    "Khá cơ bản, phù hợp người mới hơn là người đã đi làm.",
    "Bài tập ít, mình muốn có thêm đề luyện tập.",
]
REVIEW_BAD = [
    "Nội dung chưa cập nhật phiên bản mới, nhiều lệnh đã bị đổi.",
    "Giảng hơi nhanh, người mới khó theo kịp.",
]

QUESTION_THREADS = [
    ("Không chạy được ví dụ ở phút 05:30", "Em làm giống hệt video nhưng terminal báo lỗi 'module not found'. Mọi người gặp chưa ạ?",
     ["Bạn kiểm tra đã cài package chưa nhé, chạy lại lệnh cài đặt ở bài trước.", "Mình bị y hệt, xoá thư mục cache rồi cài lại là chạy."]),
    ("Nên học phần này trước hay phần sau?", "Mình thấy chương 3 dùng kiến thức chương 4, có nên học đảo thứ tự không?",
     ["Cứ học theo thứ tự nhé, chương 3 chỉ dùng phần giới thiệu, chương 4 sẽ giải thích kỹ."]),
    ("Xin tài liệu đọc thêm", "Thầy có thể gợi ý sách hoặc link đọc thêm cho phần này không ạ?",
     ["Thầy đã thêm file PDF trong mục tài liệu của bài học, em tải về nhé.", "Cảm ơn thầy ạ!"]),
    ("Bài tập cuối chương bị sai test 3", "Code của em pass 2 test đầu nhưng sai test 3, em đã xử lý trường hợp âm rồi.",
     ["Test 3 có số rất lớn, bạn để ý tràn số nhé.", "Đúng rồi, em đổi sang kiểu long là qua. Cảm ơn bạn!"]),
    ("Có áp dụng được cho dự án thực tế không?", "Kiến thức phần này dùng nhiều ở công ty không mọi người?",
     ["Dùng rất nhiều, công ty mình phỏng vấn còn hỏi phần này.", "Cực kỳ phổ biến luôn bạn."]),
    ("Giải thích giúp đoạn code ở phút 12", "Em chưa hiểu vì sao phải gọi hàm này hai lần ạ.",
     ["Lần đầu để khởi tạo, lần sau để cập nhật lại state sau khi có dữ liệu mới nhé."]),
]

FORUM_POSTS = [
    ("programming", "Lộ trình học Backend năm 2027 cho người mới", "Mình đang học năm 2, muốn theo backend. Nên chọn Go, Node.js hay Java? Mọi người chia sẻ kinh nghiệm với ạ."),
    ("learning-tips", "Cách duy trì streak học 100 ngày liên tục", "Mình vừa đạt chuỗi 100 ngày. Bí quyết: học 25 phút mỗi sáng trước khi đi làm, đặt nhắc nhở trên app và học cùng nhóm."),
    ("qna", "Làm sao để xin thực tập khi chưa có kinh nghiệm?", "Mọi người viết CV thế nào khi chưa đi làm? Có nên đưa dự án cá nhân vào không?"),
    ("project", "Khoe dự án: App quản lý chi tiêu bằng Vue 3", "Sau khoá Vue 3 mình làm app quản lý chi tiêu có biểu đồ, đăng nhập Google. Mọi người góp ý giúp mình nhé!"),
    ("design", "Góp ý giao diện landing page đầu tay", "Đây là landing page đầu tiên mình làm bằng Figma, mong được góp ý về màu sắc và bố cục."),
    ("programming", "So sánh SQL và NoSQL cho dự án thương mại điện tử", "Shop nhỏ khoảng 10k sản phẩm nên dùng PostgreSQL hay MongoDB?"),
    ("learning-tips", "Kinh nghiệm ôn thi AWS Cloud Practitioner", "Mình vừa thi đỗ 870/1000. Chia sẻ tài liệu và cách ôn trong 3 tuần."),
    ("qna", "Có nên học AI khi chưa vững toán?", "Mình yếu đại số tuyến tính, có nên học Machine Learning luôn không?"),
]

DM_LINES = [
    "Chào bạn, bạn học tới bài nào rồi?", "Mình đang ở chương 3, phần này hơi khó.", "Tối nay học nhóm qua video call không?",
    "Ok, 8h tối nhé!", "Bạn gửi mình link tài liệu hôm trước với.", "Đây nhé, file PDF thầy gửi trong nhóm.",
    "Cảm ơn bạn nhiều 🙏", "Bài tập tuần này deadline thứ mấy nhỉ?", "Chủ nhật 23h59 nha.", "Mình nộp rồi, được 9 điểm 😄",
    "Đỉnh quá! Chỉ mình phần đệ quy với.", "Mai lên lớp sớm mình giảng cho.", "Bạn có tham gia cuộc thi tuần sau không?",
    "Có chứ, đăng ký rồi.", "Cố lên nhé, mình cũng thi!",
]
TEACHER_LINES = [
    "Chào em, thầy thấy em vắng buổi học hôm qua. Em có ổn không?", "Dạ em bị ốm ạ, em xin lỗi thầy.",
    "Không sao, em xem lại bản ghi buổi học và làm bài tập trong hệ thống nhé.", "Dạ vâng ạ, em cảm ơn thầy.",
    "Bài nộp của em làm tốt, nhưng cần đặt tên biến rõ nghĩa hơn.", "Dạ em sẽ sửa lại ạ.",
]
GROUP_LINES = [
    "Chào cả nhóm! Tuần này mình học chương nào?", "Đề xuất học chương 4, ai đồng ý thì thả tim nhé.", "Đồng ý!",
    "Mình đã tổng hợp ghi chú chương 3 ở file đính kèm.", "Cảm ơn bạn, ghi chú rất chi tiết.",
    "Có ai làm xong bài tập lớn chưa?", "Mình xong 70%, còn phần test.", "Tối thứ 5 họp nhóm 20h nhé mọi người.",
    "Nhắc nhẹ: deadline nộp bài chủ nhật này.", "Ok, nhớ rồi!", "Mình vừa đạt chứng chỉ khoá SQL 🎉", "Chúc mừng bạn!!",
]


# ---------------------------------------------------------------------------
# Đợt 2: khoá học bổ sung (xử lý ở phần mở rộng của gen_seed.py để không xáo dữ liệu đợt 1)
# ---------------------------------------------------------------------------
C2 = []


def course2(**kw):
    kw.setdefault("discount", None)
    kw.setdefault("status", "published")
    kw.setdefault("code", False)
    kw.setdefault("featured", False)
    kw.setdefault("quiz", [])
    C2.append(kw)


course2(slug="java-spring-boot-microservices", title="Java Spring Boot & Microservices", category="backend", instructor="gv02",
        level="intermediate", price=1290000, discount=990000, featured=True, code=True, tags=["Java", "Docker", "PostgreSQL"],
        short="Xây hệ thống microservices với Spring Boot 3: REST, JPA, Kafka, bảo mật JWT và triển khai Kubernetes.",
        objectives=["Spring Boot 3 và Spring Data JPA", "Thiết kế microservices", "Giao tiếp bất đồng bộ với Kafka", "Bảo mật với Spring Security + JWT"],
        requirements=["Biết Java OOP cơ bản"], audience=["Backend developer Java", "Sinh viên năm 3-4"],
        sections=[("Spring Boot", ["Khởi tạo dự án với Spring Initializr", "Dependency Injection", "REST Controller", "Validation và xử lý lỗi"]),
                  ("Dữ liệu", ["Spring Data JPA", "Quan hệ entity", "Phân trang và truy vấn động", "Migration với Flyway"]),
                  ("Microservices", ["Tách service theo domain", "API Gateway", "Kafka và event-driven", "Service discovery"]),
                  ("Vận hành", ["Spring Security + JWT", "Observability với Micrometer", "Đóng gói Docker", "Triển khai lên Kubernetes"])],
        quiz=[("Annotation nào đánh dấu một REST controller?", ["@Service", "@RestController", "@Entity", "@Repository"], 1, "@RestController = @Controller + @ResponseBody."),
              ("Spring Data JPA sinh truy vấn từ đâu?", ["File XML bắt buộc", "Tên phương thức trong repository", "Annotation @Query duy nhất", "Không thể sinh"], 1, "Ví dụ findByEmail sinh WHERE email = ?."),
              ("Kafka phù hợp nhất cho?", ["Lưu file", "Truyền sự kiện bất đồng bộ giữa service", "Render giao diện", "Thay thế database quan hệ"], 1, "Kafka là nền tảng event streaming.")])
course2(slug="csharp-aspnet-core-web-api", title="C# & ASP.NET Core Web API", category="backend", instructor="gv12", level="intermediate",
        price=899000, code=True, tags=["C#", "SQL"],
        short="Lập trình C# hiện đại và xây Web API với ASP.NET Core, Entity Framework Core, xác thực và test.",
        objectives=["C# 12 và LINQ", "ASP.NET Core Minimal API", "Entity Framework Core", "Unit test với xUnit"],
        requirements=["Biết lập trình cơ bản"], audience=["Lập trình viên .NET", "Sinh viên CNTT"],
        sections=[("C#", ["Kiểu dữ liệu và record", "LINQ", "async/await", "Generic và interface"]),
                  ("ASP.NET Core", ["Minimal API", "Dependency Injection", "Middleware", "Xác thực JWT"]),
                  ("Dữ liệu & kiểm thử", ["EF Core và migration", "Repository pattern", "xUnit và Moq", "Deploy lên Azure"])],
        quiz=[("LINQ dùng để?", ["Truy vấn tập dữ liệu bằng cú pháp thống nhất", "Vẽ giao diện", "Quản lý bộ nhớ", "Mã hoá"], 0, "LINQ truy vấn collection, database, XML..."),
              ("Từ khoá nào khai báo kiểu bất biến gọn?", ["class", "record", "struct", "enum"], 1, "record hỗ trợ so sánh theo giá trị và with-expression."),
              ("EF Core là?", ["Web server", "ORM của .NET", "Thư viện test", "Trình biên dịch"], 1, "Entity Framework Core ánh xạ object với bảng.")])
course2(slug="php-laravel-tu-a-den-z", title="PHP Laravel từ A đến Z", category="backend", instructor="gv03", level="beginner", price=599000,
        discount=399000, tags=["PHP", "SQL"],
        short="Làm website bán hàng hoàn chỉnh với Laravel: Eloquent, Blade, xác thực, thanh toán và deploy.",
        objectives=["MVC với Laravel", "Eloquent ORM", "Xác thực và phân quyền", "Deploy lên VPS"],
        requirements=["Biết HTML/CSS"], audience=["Người làm web freelance", "Sinh viên"],
        sections=[("Laravel cơ bản", ["Cài đặt và cấu trúc thư mục", "Routing và Controller", "Blade template", "Form và validation"]),
                  ("Dữ liệu", ["Migration và Seeder", "Eloquent và quan hệ", "Upload ảnh sản phẩm", "Giỏ hàng với session"]),
                  ("Hoàn thiện", ["Đăng nhập với Breeze", "Queue và gửi email", "Thanh toán VietQR", "Deploy lên VPS Ubuntu"])],
        quiz=[("Eloquent là?", ["Template engine", "ORM của Laravel", "Package quản lý", "Web server"], 1, "Eloquent ánh xạ model với bảng."),
              ("Lệnh tạo migration?", ["php artisan make:migration", "composer migrate", "npm run migrate", "php migrate"], 0, "Artisan là CLI của Laravel."),
              ("Blade dùng để?", ["Viết giao diện", "Kết nối DB", "Gửi mail", "Chạy test"], 0, "Blade là template engine.")])
course2(slug="kubernetes-thuc-chien-cka", title="Kubernetes thực chiến (luyện thi CKA)", category="devops-cloud", instructor="gv09", level="advanced",
        price=1490000, featured=True, tags=["Kubernetes", "Docker", "DevOps"],
        short="Vận hành cluster Kubernetes production: workload, network, storage, bảo mật và luyện đề CKA.",
        objectives=["Kiến trúc Kubernetes", "Deployment, Service, Ingress", "Storage và cấu hình", "Troubleshooting và luyện thi CKA"],
        requirements=["Đã dùng Docker", "Biết Linux cơ bản"], audience=["DevOps engineer", "SRE"],
        sections=[("Kiến trúc", ["Control plane và node", "Dựng cluster với kubeadm", "kubectl hiệu quả", "Namespace và context"]),
                  ("Workload", ["Pod và Deployment", "Service và Ingress", "ConfigMap và Secret", "StatefulSet và PersistentVolume"]),
                  ("Vận hành", ["RBAC", "NetworkPolicy", "Backup etcd", "Troubleshooting"]),
                  ("Luyện thi", ["Cấu trúc đề CKA", "Đề mẫu số 1", "Đề mẫu số 2", "Mẹo quản lý thời gian"])],
        quiz=[("Đối tượng nào đảm bảo số bản sao Pod?", ["Service", "Deployment/ReplicaSet", "ConfigMap", "Ingress"], 1, "ReplicaSet duy trì số replica, Deployment quản lý ReplicaSet."),
              ("Lưu mật khẩu DB nên dùng?", ["ConfigMap", "Secret", "Label", "Annotation"], 1, "Secret dành cho dữ liệu nhạy cảm."),
              ("Thành phần lưu trạng thái cluster?", ["kubelet", "etcd", "kube-proxy", "CoreDNS"], 1, "etcd là kho key-value của control plane.")])
course2(slug="terraform-infrastructure-as-code", title="Terraform: Infrastructure as Code", category="devops-cloud", instructor="gv09", level="intermediate",
        price=749000, tags=["DevOps", "AWS"],
        short="Quản lý hạ tầng AWS bằng code với Terraform: module, state, workspace và CI/CD.",
        objectives=["Cú pháp HCL", "Quản lý state an toàn", "Viết module tái sử dụng", "Tích hợp CI/CD"],
        requirements=["Biết AWS cơ bản"], audience=["DevOps", "Backend developer"],
        sections=[("Terraform", ["Provider và resource", "Biến và output", "State và backend S3", "Plan, apply, destroy"]),
                  ("Tổ chức code", ["Module", "Workspace và môi trường", "Import hạ tầng có sẵn", "Pipeline Terraform trên GitHub Actions"])],
        quiz=[("Lệnh xem trước thay đổi?", ["terraform apply", "terraform plan", "terraform init", "terraform fmt"], 1, "plan hiển thị thay đổi sẽ áp dụng."),
              ("Vì sao lưu state ở backend từ xa?", ["Chạy nhanh hơn", "Chia sẻ và khoá state khi làm nhóm", "Bắt buộc", "Giảm chi phí AWS"], 1, "Backend từ xa hỗ trợ locking và làm việc nhóm.")])
course2(slug="mongodb-redis-cho-backend", title="MongoDB & Redis cho Backend Developer", category="co-so-du-lieu", instructor="gv06", level="intermediate",
        price=649000, tags=["SQL", "Node.js"],
        short="Thiết kế dữ liệu NoSQL với MongoDB và tăng tốc hệ thống bằng Redis cache, queue, rate limit.",
        objectives=["Mô hình hoá document", "Aggregation pipeline", "Redis cache và TTL", "Rate limit và queue với Redis"],
        requirements=["Đã làm backend cơ bản"], audience=["Backend developer"],
        sections=[("MongoDB", ["Document và collection", "CRUD và index", "Aggregation pipeline", "Thiết kế schema nhúng hay tham chiếu"]),
                  ("Redis", ["Kiểu dữ liệu Redis", "Cache-aside", "Rate limit", "Pub/Sub và Stream"])],
        quiz=[("Redis lưu dữ liệu chủ yếu ở đâu?", ["Ổ cứng", "Bộ nhớ RAM", "S3", "Trình duyệt"], 1, "Redis là in-memory store, có thể persist ra đĩa."),
              ("$group thuộc tính năng nào của MongoDB?", ["Index", "Aggregation pipeline", "Transaction", "Sharding"], 1, "$group là stage trong aggregation.")])
course2(slug="flutter-nang-cao-clean-architecture", title="Flutter nâng cao: Clean Architecture & BLoC", category="lap-trinh-mobile", instructor="gv04",
        level="advanced", price=999000, discount=799000, featured=True, tags=["Flutter"],
        short="Xây app Flutter quy mô lớn: Clean Architecture, BLoC, DI, offline-first và kiểm thử.",
        objectives=["Clean Architecture", "State management với BLoC", "Offline-first với Drift", "Test widget và integration"],
        requirements=["Đã làm app Flutter cơ bản"], audience=["Mobile developer"],
        sections=[("Kiến trúc", ["Vì sao cần Clean Architecture", "Domain, Data, Presentation", "Dependency injection với get_it", "Xử lý lỗi với Either"]),
                  ("BLoC", ["Cubit và Bloc", "Event transformer", "Kiểm thử BLoC", "Điều hướng với go_router"]),
                  ("Sản phẩm", ["Offline-first với Drift", "Push notification", "Flavor và CI", "Phát hành store"])],
        quiz=[("BLoC tách biệt điều gì?", ["UI và logic nghiệp vụ", "CSS và HTML", "Server và client", "Ảnh và âm thanh"], 0, "BLoC giữ logic ngoài widget."),
              ("Cubit khác Bloc ở điểm nào?", ["Cubit dùng hàm thay vì event", "Cubit chỉ dùng cho web", "Không khác", "Bloc không có state"], 0, "Cubit gọi method để emit state.")])
course2(slug="tailwind-css-thuc-chien", title="Tailwind CSS thực chiến", category="frontend", instructor="gv11", level="beginner", price=349000,
        tags=["Tailwind", "CSS", "HTML"],
        short="Dựng giao diện đẹp, nhanh với Tailwind: utility-first, responsive, dark mode và design token.",
        objectives=["Tư duy utility-first", "Responsive và dark mode", "Tuỳ biến theme", "Xây component tái sử dụng"],
        requirements=["Biết HTML/CSS"], audience=["Frontend developer"],
        sections=[("Cơ bản", ["Cài đặt Tailwind", "Spacing, màu, typography", "Flex và Grid", "Responsive"]),
                  ("Nâng cao", ["Dark mode", "Tuỳ biến tailwind.config", "Plugin", "Dự án: Dashboard quản trị"])],
        quiz=[("Tiền tố nào áp dụng style từ màn md trở lên?", ["sm:", "md:", "lg:", "dark:"], 1, "Tailwind mobile-first: md: áp dụng từ breakpoint md."),
              ("Class nào tạo flex container?", ["grid", "flex", "block", "inline"], 1, "flex = display: flex.")])
course2(slug="data-engineering-spark-airflow", title="Data Engineering với Spark & Airflow", category="khoa-hoc-du-lieu", instructor="gv07",
        level="advanced", price=1390000, code=True, tags=["Python", "Data Science"],
        short="Xây pipeline dữ liệu lớn: Spark xử lý phân tán, Airflow điều phối, kho dữ liệu và chất lượng dữ liệu.",
        objectives=["PySpark DataFrame", "Thiết kế ETL/ELT", "Điều phối với Airflow", "Data warehouse và dbt"],
        requirements=["Python và SQL vững"], audience=["Data engineer", "Data analyst muốn chuyển ngành"],
        sections=[("Spark", ["Kiến trúc Spark", "PySpark DataFrame", "Join và partition", "Tối ưu job"]),
                  ("Pipeline", ["ETL và ELT", "Airflow DAG", "Kiểm tra chất lượng dữ liệu", "dbt và data warehouse"])],
        quiz=[("Airflow dùng để?", ["Vẽ biểu đồ", "Điều phối và lập lịch pipeline", "Lưu dữ liệu", "Huấn luyện mô hình"], 1, "Airflow định nghĩa workflow bằng DAG."),
              ("Spark xử lý dữ liệu theo cách?", ["Tuần tự trên một máy", "Phân tán trên nhiều node", "Chỉ trên GPU", "Trong trình duyệt"], 1, "Spark là engine tính toán phân tán.")])
course2(slug="power-bi-phan-tich-kinh-doanh", title="Power BI cho phân tích kinh doanh", category="tin-hoc-van-phong", instructor="gv08", level="beginner",
        price=449000, discount=349000, tags=["Excel", "Data Science"],
        short="Kết nối dữ liệu, mô hình hoá, DAX và dashboard doanh thu cho dân kinh doanh.",
        objectives=["Power Query", "Mô hình dữ liệu sao", "DAX cơ bản", "Dashboard tương tác"],
        requirements=["Biết Excel"], audience=["Nhân viên kinh doanh", "Kế toán, quản lý"],
        sections=[("Dữ liệu", ["Kết nối nguồn dữ liệu", "Làm sạch với Power Query", "Mô hình dữ liệu sao", "Quan hệ bảng"]),
                  ("Phân tích", ["DAX: CALCULATE", "Time intelligence", "Visual và slicer", "Dashboard doanh thu"])],
        quiz=[("Hàm DAX quan trọng nhất để đổi ngữ cảnh lọc?", ["SUM", "CALCULATE", "IF", "RELATED"], 1, "CALCULATE thay đổi filter context."),
              ("Mô hình sao gồm?", ["Bảng fact và các bảng dimension", "Một bảng duy nhất", "Chỉ bảng dimension", "Bảng tạm"], 0, "Fact ở giữa, dimension xung quanh.")])
course2(slug="computer-vision-opencv", title="Thị giác máy tính với OpenCV & YOLO", category="tri-tue-nhan-tao", instructor="gv07", level="intermediate",
        price=1090000, code=True, tags=["Python", "Machine Learning", "PyTorch"],
        short="Xử lý ảnh với OpenCV và nhận diện vật thể thời gian thực với YOLO cho bài toán giao thông.",
        objectives=["Xử lý ảnh cơ bản", "Phát hiện cạnh và đường viền", "Nhận diện vật thể với YOLO", "Triển khai trên camera"],
        requirements=["Python cơ bản"], audience=["Kỹ sư AI", "Sinh viên"],
        sections=[("OpenCV", ["Đọc và hiển thị ảnh", "Không gian màu", "Lọc ảnh và làm mờ", "Phát hiện cạnh Canny"]),
                  ("Deep learning", ["Bài toán nhận diện vật thể", "Huấn luyện YOLO", "Đếm xe trên video", "Triển khai lên Jetson"])],
        quiz=[("OpenCV đọc ảnh mặc định theo thứ tự kênh?", ["RGB", "BGR", "HSV", "Gray"], 1, "OpenCV dùng BGR."),
              ("YOLO là viết tắt của?", ["You Only Look Once", "Your Own Learning Object", "Yet Another Linear Optimizer", "Không viết tắt"], 0, "YOLO dự đoán một lần trên toàn ảnh.")])
course2(slug="kiem-thu-phan-mem-selenium", title="Kiểm thử phần mềm & Automation với Selenium", category="lap-trinh-web", instructor="gv10", level="beginner",
        price=549000, tags=["JavaScript", "Python"],
        short="Từ test thủ công đến automation: test case, bug report, Selenium, Playwright và CI.",
        objectives=["Quy trình kiểm thử", "Viết test case và bug report", "Automation với Selenium/Playwright", "Chạy test trên CI"],
        requirements=["Không cần kiến thức trước"], audience=["Người muốn làm QA/Tester"],
        sections=[("Kiểm thử thủ công", ["Vòng đời kiểm thử", "Viết test case", "Báo lỗi hiệu quả", "Kiểm thử API với Postman"]),
                  ("Automation", ["Selenium WebDriver", "Page Object Model", "Playwright", "Chạy test trên GitHub Actions"])],
        quiz=[("Page Object Model giúp gì?", ["Tăng tốc mạng", "Tách locator/thao tác trang khỏi kịch bản test", "Tạo dữ liệu", "Vẽ biểu đồ"], 1, "POM giảm trùng lặp và dễ bảo trì."),
              ("Bug report tốt cần có?", ["Chỉ tiêu đề", "Các bước tái hiện, kết quả mong đợi và thực tế", "Ý kiến cá nhân", "Ảnh đại diện"], 1, "Đủ thông tin để dev tái hiện lỗi.")])
course2(slug="system-design-phong-van", title="System Design cho phỏng vấn", category="khoa-hoc-may-tinh", instructor="gv02", level="advanced",
        price=1190000, featured=True, tags=["Thuật toán", "DevOps"],
        short="Thiết kế hệ thống quy mô lớn: cache, sharding, queue, CAP và 10 bài phỏng vấn kinh điển.",
        objectives=["Ước lượng quy mô", "Cache, CDN, load balancer", "Sharding và replication", "Giải 10 bài system design"],
        requirements=["Có kinh nghiệm backend"], audience=["Kỹ sư chuẩn bị phỏng vấn senior"],
        sections=[("Nền tảng", ["Ước lượng QPS và dung lượng", "Load balancer", "Cache và CDN", "Định lý CAP"]),
                  ("Dữ liệu", ["Replication", "Sharding", "Message queue", "Consistency patterns"]),
                  ("Bài phỏng vấn", ["Thiết kế URL shortener", "Thiết kế news feed", "Thiết kế chat realtime", "Thiết kế hệ thống thanh toán"])],
        quiz=[("CAP nói rằng khi có phân vùng mạng phải chọn giữa?", ["Cache và DB", "Consistency và Availability", "SQL và NoSQL", "CPU và RAM"], 1, "Khi partition xảy ra, chọn C hoặc A."),
              ("Sharding là?", ["Sao lưu dữ liệu", "Chia dữ liệu ra nhiều node theo khoá", "Nén dữ liệu", "Mã hoá"], 1, "Mỗi shard giữ một phần dữ liệu.")])
course2(slug="tieng-anh-cho-dan-it", title="Tiếng Anh cho dân IT", category="tin-hoc-van-phong", instructor="gv08", level="all_levels", price=399000,
        tags=["Excel"],
        short="Đọc tài liệu kỹ thuật, viết email, họp daily và phỏng vấn tiếng Anh tự tin.",
        objectives=["Từ vựng chuyên ngành", "Đọc tài liệu kỹ thuật", "Viết email và PR description", "Phỏng vấn tiếng Anh"],
        requirements=["Tiếng Anh cơ bản"], audience=["Lập trình viên", "Tester, BA"],
        sections=[("Đọc & viết", ["300 từ vựng IT thông dụng", "Đọc documentation", "Viết email công việc", "Viết commit và PR"]),
                  ("Nghe & nói", ["Daily stand-up", "Trình bày giải pháp", "Phỏng vấn behavioral", "Phỏng vấn kỹ thuật"])],
        quiz=[("\"Deprecated\" nghĩa là?", ["Mới ra mắt", "Không còn khuyến khích dùng, sắp bị bỏ", "Bị lỗi", "Bảo mật"], 1, "Deprecated: vẫn chạy nhưng sẽ bị loại bỏ."),
              ("Câu nào phù hợp trong daily stand-up?", ["I will do everything", "Yesterday I fixed the login bug, today I'll write tests", "No comment", "Ask my manager"], 1, "Nêu việc hôm qua, hôm nay, vướng mắc.")])
course2(slug="scratch-lap-trinh-cho-tre", title="Scratch: Lập trình cho trẻ 8-12 tuổi", category="khoa-hoc-may-tinh", instructor="gv05", level="beginner",
        price=0, tags=["Thuật toán"],
        short="Khoá miễn phí: bé tự làm game và hoạt hình bằng kéo thả khối lệnh, rèn tư duy logic.",
        objectives=["Làm quen khối lệnh", "Vòng lặp và điều kiện", "Làm game đơn giản", "Chia sẻ dự án"],
        requirements=["Biết dùng chuột và bàn phím"], audience=["Học sinh tiểu học", "Phụ huynh đồng hành cùng con"],
        sections=[("Làm quen", ["Giao diện Scratch", "Nhân vật và sân khấu", "Chuyển động", "Âm thanh"]),
                  ("Làm game", ["Vòng lặp", "Điều kiện nếu-thì", "Biến điểm số", "Game hứng táo"])],
        quiz=[("Khối nào lặp lại mãi mãi?", ["lặp lại 10", "liên tục", "nếu-thì", "đợi 1 giây"], 1, "Khối 'liên tục' lặp không dừng."),
              ("Biến dùng để?", ["Đổi màu nền", "Ghi nhớ giá trị như điểm số", "Phát nhạc", "Xoá nhân vật"], 1, "Biến lưu dữ liệu thay đổi.")])
course2(slug="iot-arduino-esp32", title="IoT với Arduino & ESP32", category="lap-trinh-game", instructor="gv12", level="beginner", price=699000,
        code=True, tags=["C++"],
        short="Làm nhà thông minh mini: cảm biến, relay, WiFi, MQTT và điều khiển qua điện thoại.",
        objectives=["Lập trình Arduino", "Đọc cảm biến", "Kết nối WiFi với ESP32", "MQTT và dashboard"],
        requirements=["Bộ kit Arduino/ESP32 (có danh sách gợi ý)"], audience=["Học sinh, sinh viên thích điện tử"],
        sections=[("Arduino", ["Arduino IDE", "Đèn LED và nút bấm", "Cảm biến nhiệt độ DHT22", "Điều khiển relay"]),
                  ("IoT", ["ESP32 và WiFi", "Giao thức MQTT", "Dashboard Node-RED", "Dự án: nhà thông minh mini"])],
        quiz=[("Hàm nào chạy lặp liên tục trong Arduino?", ["setup()", "loop()", "main()", "run()"], 1, "loop() chạy lặp sau setup()."),
              ("MQTT hoạt động theo mô hình?", ["Request/response", "Publish/subscribe", "Peer-to-peer", "Polling"], 1, "Client publish/subscribe qua broker.")])

COURSES_MORE = C2
TAGS_MORE = ["Java", "PHP"]
